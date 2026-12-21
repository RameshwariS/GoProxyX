# GoProxyX — API Gateway

> Go · Redis · PostgreSQL · Docker · JWT

A production-style API Gateway built in Go. Acts as the single entry point for all client requests. Instead of clients calling `user-service` or `item-service` directly, every request passes through the gateway first.

---

## What It Does

Every request passes through these layers before reaching any service:

| Layer | What it does |
|---|---|
| **RequestID** | Gives every request a random ID, returned as `X-Request-ID` and included in every log line |
| **Logger** | Records every request — method, path, status code, latency, request ID |
| **Recover** | Turns a panic into a clean `500` instead of crashing the gateway |
| **Auth** | Validates the JWT (HS256, `exp` required), rejects anything invalid with `401` |
| **RateLimit** | Enforces per-user request limits via a Redis token bucket |
| **Router / Proxy** | Reverse proxies to the correct backend and sets the verified `X-User-ID` header |

---

## Architecture

```
Request arrives at :3000
   │
   ├── /health  → 200 (liveness, no auth)
   ├── /ready   → 200 if Redis is reachable, else 503 (readiness, no auth)
   │
   ▼
RequestID   ← assigns X-Request-ID
   ▼
Logger      ← starts timer, wraps ResponseWriter
   ▼
Recover     ← catches panics → 500
   ▼
Auth        ← checks JWT token
   │  ✗ invalid → 401 Unauthorized (stops here)
   │  ✓ valid   → stores user_id in context
   ▼
RateLimit   ← checks token bucket in Redis
   │  ✗ empty  → 429 Too Many Requests (stops here)
   │  ✓ tokens → deducts one token, continues
   ▼
Router      ← picks service based on URL path,
   │          replaces any client-sent X-User-ID with the verified user_id
   ├── /users/*  → http://user-service:3002
   └── /items/*  → http://item-service:3001  →  PostgreSQL
   │
   ▼
Response travels back through Logger → logged with status + latency
```

---

## Project Structure

```
api-gateway-project/
├── gateway/
│   ├── main.go                    entry point — config, middleware chain, server, shutdown
│   ├── router.go                  path-prefix router and reverse proxy
│   ├── middleware/
│   │   ├── request.go             request ID + panic recovery
│   │   ├── logger.go              logs every request
│   │   ├── auth.go                validates JWT tokens
│   │   └── ratelimit.go           token bucket rate limiting via Redis (Lua script)
│   ├── cmd/gentoken/main.go       CLI tool to generate test JWT tokens
│   └── Dockerfile
├── user-service/                  GET /users and GET /users/{id} (in-memory)
├── item-service/                  items marketplace backed by PostgreSQL
│   ├── migrations/001_init.up.sql schema (users, items, orders)
│   └── seed.sql                   sample sellers and items
├── docker-compose.yml             runs all 5 containers together
└── .env.example                   copy to .env and fill in
```

---

## Prerequisites

| Tool | Version | Check |
|---|---|---|
| Go | 1.24+ | `go version` |
| Docker | Any recent | `docker --version` |
| Docker Compose | v2 | `docker compose version` |

---

## How to Run

**1. Clone the project**

```bash
git clone https://github.com/RameshwariS/GoProxyX.git
cd GoProxyX/api-gateway-project
```

**2. Create your `.env`**

```bash
cp .env.example .env
```

Then set `JWT_SECRET` (at least 32 characters) and `POSTGRES_PASSWORD`. To generate a secret:

```bash
openssl rand -hex 32
```

**3. Start all containers**

```bash
docker compose up --build
```

On first start, Postgres runs the migration and seed files automatically, and `item-service` waits until Postgres is healthy. The gateway runs at `http://localhost:3000`.

> All requests must go through the gateway — never call services directly.

---

## Generate a Test Token

Every request (except `/health` and `/ready`) requires a JWT token. `gentoken` reads `JWT_SECRET` from the environment, so load your `.env` first:

```bash
set -a; . ./.env; set +a
cd gateway
TOKEN=$(go run ./cmd/gentoken --user=1)
```

| Flag | Default | Description |
|---|---|---|
| `--user` | *(required)* | User ID to embed in the token. `item-service` expects a numeric ID (seeded users are `1`, `2`, `3`) |
| `--secret` | `$JWT_SECRET` | Must match the gateway's `JWT_SECRET`; at least 32 characters |
| `--expires` | `24h` | How long the token is valid |

---

## API Endpoints

### Health and readiness (no token)
```bash
curl -i http://localhost:3000/health   # liveness  → 200
curl -i http://localhost:3000/ready    # readiness → 200, or 503 if Redis is down
```

### Users
```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:3000/users
curl -H "Authorization: Bearer $TOKEN" http://localhost:3000/users/1
```
```json
[{ "id": 1, "name": "Alice" }, { "id": 2, "name": "Bob" }]
```

### Items
```bash
# list items on sale (optional: ?q=search&limit=20)
curl -H "Authorization: Bearer $TOKEN" "http://localhost:3000/items?limit=2"

# get one item
curl -H "Authorization: Bearer $TOKEN" http://localhost:3000/items/1

# create an item (seller = the user in your token)
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"title":"Old camera","description":"Works fine","price_jpy":5000}' \
  http://localhost:3000/items

# buy an item (buyer = the user in your token)
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:3000/items/3/purchase
```
```json
{ "id": 1, "item_id": 3, "buyer_id": 1, "price_jpy": 4800, "created_at": "..." }
```

Purchase errors: `403 own_item` (you are the seller), `409 already_sold`, `404 not_found`.

---

## Testing Every Feature

**Unit tests**
```bash
cd gateway && go test ./...
```

**1 — No token (expect 401)**
```bash
curl -i http://localhost:3000/users
```

**2 — Invalid token (expect 401)**
```bash
curl -i -H "Authorization: Bearer faketoken" http://localhost:3000/users
```

**3 — Valid token (expect 200)**
```bash
curl -i -H "Authorization: Bearer $TOKEN" http://localhost:3000/users
```

**4 — Identity cannot be spoofed**

The gateway overwrites `X-User-ID` with the user from the token, so this request is treated as user `1`, not `2`:
```bash
curl -i -X POST -H "X-User-ID: 2" -H "Authorization: Bearer $TOKEN" \
  http://localhost:3000/items/1/purchase
```

**5 — Rate limit (expect 429 after 10 requests)**
```bash
for i in $(seq 1 15); do
  printf "%s " $(curl -s -o /dev/null -w "%{http_code}" \
    -H "Authorization: Bearer $TOKEN" http://localhost:3000/users)
done; echo
# 200 200 200 200 200 200 200 200 200 200 429 429 429 429 429
```

**6 — Rate limit headers**
```bash
curl -i -H "Authorization: Bearer $TOKEN" http://localhost:3000/users
# X-RateLimit-Limit: 10
# X-RateLimit-Remaining: 9
```

**7 — Inspect Redis directly**
```bash
docker compose exec redis redis-cli HGETALL ratelimit:user:1
```

**8 — Wait and retry**
```bash
sleep 5    # bucket refills at 2 tokens/sec — full again after 5 seconds
curl -i -H "Authorization: Bearer $TOKEN" http://localhost:3000/users
```

**9 — Redis down (fail-open)**
```bash
docker compose stop redis
curl -i -H "Authorization: Bearer $TOKEN" http://localhost:3000/users   # still 200, rate limiting disabled
curl -i http://localhost:3000/ready                                     # 503
docker compose start redis
```

---

## Environment Variables

Set these in `api-gateway-project/.env` (copy `.env.example`):

| Variable | Used by | Description |
|---|---|---|
| `JWT_SECRET` | gateway, gentoken | Secret for signing and verifying JWTs; at least 32 characters |
| `REDIS_ADDR` | gateway | Redis address, e.g. `redis:6379` |
| `USER_SERVICE_URL` | gateway | e.g. `http://user-service:3002` |
| `ITEM_SERVICE_URL` | gateway | e.g. `http://item-service:3001` |
| `POSTGRES_USER` | postgres, item-service | Database user |
| `POSTGRES_PASSWORD` | postgres, item-service | Database password |
| `POSTGRES_DB` | postgres, item-service | Database name |

`item-service` gets `DATABASE_URL` built from the three `POSTGRES_*` values in `docker-compose.yml`.

> **Never commit `.env`.** It is already in `.gitignore`.

---

## Rate Limiting

Uses the **Token Bucket** algorithm. Each user gets their own bucket in Redis, updated atomically by a Lua script that uses Redis's own clock (`TIME`), so every gateway replica sees the same time.

| Setting | Value | Meaning |
|---|---|---|
| Max tokens | 10 | Bucket capacity — max requests in a burst |
| Refill rate | 2.0 / second | Tokens added per second |
| Redis key | `ratelimit:user:{id}` | One bucket per user |
| Key TTL | 10 seconds | `ceil(max / rate) × 2` — an idle bucket would be full by then anyway |
| Redis timeout | 50 ms | Per-request limit on the Redis call |
| On Redis failure | Fail open | Requests are allowed; switch `FailOpen` to `false` to return `503` instead |

**Reset a user's bucket for testing:**
```bash
docker compose exec redis redis-cli DEL ratelimit:user:1
```

---

## Common Errors

| Status | Cause | Fix |
|---|---|---|
| `401` | Missing, invalid or expired JWT | Generate a token with `gentoken` using the same `JWT_SECRET` |
| `429` | Rate limit exceeded | Wait — check the `Retry-After` header |
| `404` | URL path has no matching route | Only `/users`, `/items`, `/health`, `/ready` are valid |
| `502` | Backend service is down | Check `docker compose ps` |
| `401 unauthenticated` from items | Token's `user_id` isn't numeric | Use `--user=1` (not `u1`) for item endpoints |

---

## Useful Docker Commands

```bash
docker compose up --build        # build and start everything
docker compose logs -f gateway   # follow gateway logs
docker compose stop user-service # test 502 handling
docker compose exec redis redis-cli
docker compose exec postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB"
```

---

## Middleware Order Explained

```
RequestID → Logger → Recover → Auth → RateLimit → Router
```

| Position | Middleware | Why here |
|---|---|---|
| 1st | RequestID | So the ID is available to every later log line |
| 2nd | Logger | Wraps everything to log ALL outcomes including 401s, 429s and panics |
| 3rd | Recover | Inside Logger, so a panic is still timed and logged as a clean 500 |
| 4th | Auth | Must run before RateLimit — RateLimit needs the user_id Auth puts in context |
| 5th | RateLimit | Must run before the proxy — no point forwarding a request you'll reject |
| 6th | Router | Only reached if Auth and RateLimit both passed |

**How Auth passes user_id along:** Go's request `context` travels with every request. Auth stores the user ID under a private key type, and other code reads it with `middleware.UserIDFrom(ctx)`. The proxy then copies it into the `X-User-ID` header for backends.

---

## How to Stop

```bash
docker compose down      # stop all containers (data preserved)
docker compose down -v   # also delete Redis/Postgres data; schema + seed re-run on next start
```

The gateway shuts down gracefully on `SIGTERM` — it finishes in-progress requests (up to 10 s) before stopping.
