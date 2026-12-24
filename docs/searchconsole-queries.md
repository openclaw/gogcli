# Search Console query requests

`gog searchconsole query` accepts a complete Search Analytics request with
`--request` (inline JSON, `@file`, a file path, or `-` for stdin). Use `type` for
the search type. The deprecated `searchType` input is still accepted, but is
normalized to `type`; when both are supplied, `type` takes precedence. Requests
send only the canonical field because Google rejects the two fields together.

The request also preserves the API's `scope` field. For example, to request
generative AI performance for web search:

```sh
gog searchconsole query sc-domain:example.com --request \
  '{"startDate":"2026-11-18","endDate":"2026-12-10","type":"web","scope":"GENERATIVE_AI"}'
```

Omitting `scope` retains the API's default overall performance report. Scope
availability and supported search-type combinations are determined by Google.
