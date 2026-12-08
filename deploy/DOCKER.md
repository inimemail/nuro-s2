# Sub2API Docker Image

Sub2API is an AI API Gateway Platform for distributing and managing AI product subscription API quotas.

## Quick Start

```bash
docker run -d \
  --name sub2api \
  -p 8080:8080 \
  -e DATABASE_URL="postgres://user:pass@host:5432/sub2api" \
  -e REDIS_URL="redis://host:6379" \
  weishaw/sub2api:latest
```

## Docker Compose

```yaml
version: '3.8'

services:
  sub2api:
    image: weishaw/sub2api:latest
    ports:
      - "8080:8080"
    environment:
      - DATABASE_URL=postgres://postgres:postgres@db:5432/sub2api?sslmode=disable
      - REDIS_URL=redis://redis:6379
    depends_on:
      - db
      - redis

  db:
    image: postgres:15-alpine
    environment:
      - POSTGRES_USER=postgres
      - POSTGRES_PASSWORD=postgres
      - POSTGRES_DB=sub2api
    volumes:
      - postgres_data:/var/lib/postgresql/data

  redis:
    image: redis:7-alpine
    volumes:
      - redis_data:/data

volumes:
  postgres_data:
  redis_data:
```

## Environment Variables

| Variable | Description | Required | Default |
|----------|-------------|----------|---------|
| `DATABASE_URL` | PostgreSQL connection string | Yes | - |
| `REDIS_URL` | Redis connection string | Yes | - |
| `PORT` | Server port | No | `8080` |
| `GIN_MODE` | Gin framework mode (`debug`/`release`) | No | `release` |

## Reverse Proxy and Slow Request Uploads

When Nginx, Caddy, or another reverse proxy sits in front of Sub2API, account for request-body limits and body-read timeouts at both layers. With request buffering enabled, the proxy can wait for the entire client upload before forwarding it, so Sub2API's upload timers only apply after forwarding starts. With streaming uploads, both layers can time out while the upload is in progress. The client receives a proxy error if the proxy closes the request before Sub2API can send its structured timeout response.

Configure the proxy's body-size limit to match the API request sizes you intend to accept. Set its body-read timeout long enough for the application's configured idle and total upload windows, with a margin for proxy buffering and network delay. For Nginx, `client_body_timeout` is an idle timeout between successive reads, while `client_max_body_size` sets the request-body limit. Apply equivalent settings when using another proxy. Keep the existing HAProxy connection and stream timeouts aligned with the deployed Go and Edge settings.

Verify the path with a slowly progressing upload, an upload that stops before completion, and a normal large upload. Confirm which layer closes each request and check that the client receives the expected application timeout response when the application limit is reached first.

## Supported Architectures

- `linux/amd64`
- `linux/arm64`

## Tags

- `latest` - Latest stable release
- `x.y.z` - Specific version
- `x.y` - Latest patch of minor version
- `x` - Latest minor of major version

## Links

- [GitHub Repository](https://github.com/weishaw/sub2api)
- [Documentation](https://github.com/weishaw/sub2api#readme)
