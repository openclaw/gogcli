package cmd

import (
	"context"

	youtube "google.golang.org/api/youtube/v3"

	"github.com/openclaw/gogcli/internal/config"
	"github.com/openclaw/gogcli/internal/googleapi"
)

func getYouTubeAPIKey(ctx context.Context) (string, error) {
	cfg, err := loadConfig(ctx)
	if err != nil {
		return "", err
	}
	key := config.GetValue(cfg, config.KeyYoutubeAPIKey)
	if key == "" {
		return "", usage("YouTube API key required: set config youtube_api_key KEY or GOG_YOUTUBE_API_KEY")
	}
	return key, nil
}

func getYouTubeServiceWithAPIKey(ctx context.Context) (*youtube.Service, error) {
	key, err := getYouTubeAPIKey(ctx)
	if err != nil && !googleapi.APIBaseURLEnabled(ctx) {
		return nil, err
	}
	return callService(ctx, key, "youtube API key", runtimeServices(ctx).YouTubeAPIKey)
}

func getYouTubeServiceForAccount(ctx context.Context, account string) (*youtube.Service, error) {
	return callService(ctx, account, "youtube account", runtimeServices(ctx).YouTubeAccount)
}

func getYouTubeCommentsServiceForAccount(ctx context.Context, account string) (*youtube.Service, error) {
	return callService(ctx, account, "youtube comments", runtimeServices(ctx).YouTubeComments)
}

func getYouTubeWriteServiceForAccount(ctx context.Context, account string) (*youtube.Service, error) {
	return callService(ctx, account, "youtube write", runtimeServices(ctx).YouTubeWrite)
}
