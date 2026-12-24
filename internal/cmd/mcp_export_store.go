package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	errMCPSnapshotCapacity = errors.New("snapshot capacity exhausted")
	errMCPSnapshotExpired  = errors.New("snapshot unavailable or expired")
	errMCPSnapshotMismatch = errors.New("snapshot object mismatch")
	errMCPSnapshotClosed   = errors.New("snapshot store closed")
)

type (
	mcpSnapshotKey    struct{ Partition, Object string }
	mcpSnapshotLimits struct {
		Bytes            int64
		Entries, Fetches int
	}
)

type mcpSnapshotInfo struct {
	ID        string              `json:"snapshot_id"`
	Size      int64               `json:"size"`
	SHA256    string              `json:"sha256"`
	ExpiresAt time.Time           `json:"expires_at"`
	Metadata  gmailExportMetadata `json:"-"`
}
type (
	mcpSnapshotFetch func(context.Context) ([]byte, gmailExportMetadata, error)
	mcpSnapshotEntry struct {
		key       mcpSnapshotKey
		info      mcpSnapshotInfo
		data      []byte
		timer     *time.Timer
		refs      int
		unclaimed int
		pinned    bool
		expired   bool
	}
)

type mcpSnapshotPending struct {
	done      chan struct{}
	cancel    context.CancelFunc
	waiters   int
	abandoned bool
	reserve   int64
	entry     *mcpSnapshotEntry
	err       error
}
type mcpSnapshotStore struct {
	mu sync.Mutex

	limits  mcpSnapshotLimits
	now     func() time.Time
	entries map[string]*mcpSnapshotEntry
	keys    map[mcpSnapshotKey]*mcpSnapshotEntry
	pending map[mcpSnapshotKey]*mcpSnapshotPending
	bytes   int64
	wg      sync.WaitGroup
	leases  sync.WaitGroup
	closed  bool
}
type mcpSnapshotLease struct {
	Info  mcpSnapshotInfo
	store *mcpSnapshotStore
	entry *mcpSnapshotEntry
	once  sync.Once
}

func newMCPSnapshotStore(limits mcpSnapshotLimits) (*mcpSnapshotStore, error) {
	if limits.Bytes <= 0 || limits.Entries <= 0 || limits.Fetches <= 0 {
		return nil, fmt.Errorf("invalid snapshot limits")
	}
	return &mcpSnapshotStore{limits: limits, now: time.Now, entries: map[string]*mcpSnapshotEntry{}, keys: map[mcpSnapshotKey]*mcpSnapshotEntry{}, pending: map[mcpSnapshotKey]*mcpSnapshotPending{}}, nil
}

func (s *mcpSnapshotStore) Acquire(ctx context.Context, key mcpSnapshotKey, reserve int64, fetch mcpSnapshotFetch) (*mcpSnapshotLease, error) {
	return s.acquire(ctx, key, reserve, true, fetch)
}

func (s *mcpSnapshotStore) acquire(ctx context.Context, key mcpSnapshotKey, reserve int64, reuse bool, fetch mcpSnapshotFetch) (*mcpSnapshotLease, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errMCPSnapshotClosed
	}
	s.expireLocked()
	if entry := s.keys[key]; reuse && entry != nil {
		lease := s.leaseLocked(entry)
		s.mu.Unlock()
		return lease, nil
	}
	p := s.pending[key]
	if p == nil {
		if reserve <= 0 || reserve > s.limits.Bytes-s.bytes || len(s.entries)+len(s.pending) >= s.limits.Entries || len(s.pending) >= s.limits.Fetches {
			s.mu.Unlock()
			return nil, errMCPSnapshotCapacity
		}
		fetchCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		p = &mcpSnapshotPending{done: make(chan struct{}), cancel: cancel, reserve: reserve}
		s.pending[key] = p
		s.bytes += reserve
		s.wg.Add(1)
		go s.fetch(fetchCtx, key, p, reuse, fetch)
	}
	p.waiters++
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		s.mu.Lock()
		p.waiters--
		if p.entry != nil {
			p.entry.unclaimed--
		}
		s.releaseUnpinnedLocked(p.entry)
		if p.waiters == 0 {
			p.abandoned = true
			p.cancel()
		}
		s.mu.Unlock()
		return nil, ctx.Err()
	case <-p.done:
		s.mu.Lock()
		p.waiters--
		if p.entry != nil {
			p.entry.unclaimed--
		}
		if err := ctx.Err(); err != nil {
			s.releaseUnpinnedLocked(p.entry)
			s.mu.Unlock()
			return nil, err
		}
		if p.abandoned && p.err != nil {
			s.mu.Unlock()
			return s.acquire(ctx, key, reserve, reuse, fetch)
		}
		if p.err != nil {
			s.mu.Unlock()
			return nil, p.err
		}
		if s.closed || p.entry.expired {
			s.mu.Unlock()
			return nil, errMCPSnapshotExpired
		}
		lease := s.leaseLocked(p.entry)
		s.mu.Unlock()
		return lease, nil
	}
}

func (s *mcpSnapshotStore) fetch(ctx context.Context, key mcpSnapshotKey, p *mcpSnapshotPending, reuse bool, fetch mcpSnapshotFetch) {
	defer s.wg.Done()
	defer p.cancel()
	data, info, err := fetch(ctx)
	var entry *mcpSnapshotEntry
	if err == nil && int64(len(data)) > p.reserve {
		err = errMCPSnapshotCapacity
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		var id [16]byte
		_, err = rand.Read(id[:])
		sum := sha256.Sum256(data)
		info.Size = int64(len(data))
		entry = &mcpSnapshotEntry{key: key, data: data, info: mcpSnapshotInfo{ID: hex.EncodeToString(id[:]), Size: info.Size, SHA256: hex.EncodeToString(sum[:]), Metadata: info}}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending, key)
	s.bytes -= p.reserve
	if err == nil && (s.closed || ctx.Err() != nil) {
		err = errMCPSnapshotClosed
		if ctx.Err() != nil {
			err = ctx.Err()
		}
	}
	if err != nil {
		p.err = err
	} else {
		entry.pinned = reuse
		entry.unclaimed = p.waiters
		const ttl = 15 * time.Minute
		entry.info.ExpiresAt = s.now().Add(ttl)
		entry.timer = time.AfterFunc(ttl, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.expireLocked()
		})
		s.entries[entry.info.ID] = entry
		s.keys[key] = entry
		s.bytes += entry.info.Size
		p.entry = entry
	}
	close(p.done)
}

func (s *mcpSnapshotStore) AcquireID(key mcpSnapshotKey, id string) (*mcpSnapshotLease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errMCPSnapshotClosed
	}
	s.expireLocked()
	entry := s.entries[id]
	if entry == nil || entry.expired {
		return nil, errMCPSnapshotExpired
	}
	if entry.key != key {
		return nil, errMCPSnapshotMismatch
	}
	return s.leaseLocked(entry), nil
}

func (s *mcpSnapshotStore) leaseLocked(entry *mcpSnapshotEntry) *mcpSnapshotLease {
	entry.refs++
	s.leases.Add(1)
	return &mcpSnapshotLease{Info: entry.info, store: s, entry: entry}
}

func (l *mcpSnapshotLease) ReadAt(data []byte, offset int64) (int, error) {
	return bytes.NewReader(l.entry.data).ReadAt(data, offset)
}

func (l *mcpSnapshotLease) Release() {
	l.once.Do(func() {
		s := l.store
		s.mu.Lock()
		defer s.mu.Unlock()
		l.entry.refs--
		s.leases.Done()
		s.releaseUnpinnedLocked(l.entry)
	})
}

func (s *mcpSnapshotStore) expireLocked() {
	now := s.now()
	for _, e := range s.entries {
		if !e.info.ExpiresAt.After(now) {
			e.expired = true
			if s.keys[e.key] == e {
				delete(s.keys, e.key)
			}
			if e.refs == 0 {
				s.removeLocked(e)
			}
		}
	}
}

func (s *mcpSnapshotStore) removeLocked(e *mcpSnapshotEntry) {
	delete(s.entries, e.info.ID)
	if s.keys[e.key] == e {
		delete(s.keys, e.key)
	}
	s.bytes -= e.info.Size
	e.timer.Stop()
	e.data = nil
}

func (s *mcpSnapshotStore) Close() error {
	s.mu.Lock()
	s.closed = true
	for _, p := range s.pending {
		p.cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
	s.leases.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		s.removeLocked(e)
	}
	s.entries = map[string]*mcpSnapshotEntry{}
	s.keys = map[mcpSnapshotKey]*mcpSnapshotEntry{}
	return nil
}

func (s *mcpSnapshotStore) releaseUnpinnedLocked(e *mcpSnapshotEntry) {
	if e != nil && e.refs == 0 && e.unclaimed == 0 && (e.expired || !e.pinned) && s.entries[e.info.ID] == e {
		s.removeLocked(e)
	}
}

func (l *mcpSnapshotLease) pin() {
	l.store.mu.Lock()
	defer l.store.mu.Unlock()
	l.entry.pinned = true
}
