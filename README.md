# Semantic

[![CI](https://github.com/aekam27/Semantic/actions/workflows/ci.yml/badge.svg)](https://github.com/aekam27/Semantic/actions/workflows/ci.yml)

Find documents by meaning in MongoDB Atlas or Elasticsearch. The Go API checks the caller, asks a private Python service to embed the query and sends the vector to the configured index. Redis stores sessions and rate limits across API instances.

For example, a search for “How do I sign in again?” can retrieve a document titled “Account” that explains password recovery. The integration test runs this search and two others against both engines.

## Try it with sample data

Use the [Apple silicon Mac or Linux x86-64 bundle](https://github.com/aekam27/Semantic/releases/latest) or build from source with Go 1.27.5 or newer. Both bundles include the API executable, Python service and test scripts. The Mac command-line binary is ad hoc signed and unnotarized.

Use Python 3.12 or 3.13 and Docker Compose v2 for the sample. Run these commands inside the extracted directory or repository root. The first run downloads container images, Python packages and a pinned MiniLM model.

```sh
# Only needed when running from source
go build -o semantic .

# Run from either the source directory or the bundle
python3 -m venv .venv
. .venv/bin/activate
python -m pip install -r python_server/requirements-test.txt
docker compose up -d
python scripts/test_stack.py ./semantic
docker compose down -v
```

This starts dedicated Redis, Atlas Local and Elasticsearch containers on loopback ports 16379, 27018 and 19200. The test launches a model worker and two API processes, creates temporary indexes and uses generated credentials. It checks 24 concurrent sessions, ranking, projections, gzip, limits and revocation. It removes its indexes and stops its processes on exit. Use the final Compose command to remove the **test** containers and volumes even if a check fails. Start fresh containers for a repeat run so the previous minute’s rate counters are gone.

For Elasticsearch alone, run `docker compose up -d redis elasticsearch` and add `--elastic-only` to the test. Keep this disposable Compose setup separate from data you want to retain.

## Upgrading to 1.0

- Create a distinct `TOKEN_ISSUER_KEY` for trusted server-side clients. Send it as `X-API-Key` when requesting a token. The issuer must check the user's identity before supplying their email. Keep this key and `JWT_SECRET` out of mobile and browser clients.
- Replace all old API instances together. Stop the old public token endpoint before serving traffic. Reissue sessions after upgrading. Version 1.0 ignores the legacy `userToken` key and checks a separate expiring Redis key for each token.
- The two search routes share a per-IP budget. A reverse proxy counts as one peer. Size the budget accordingly. Gzip is now negotiated through `Accept-Encoding`, and an empty result is `{"data":[]}`.
- Reuse existing vectors only if they match the embedding model and dimension. The default service uses [all-MiniLM-L6-v2](https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2/tree/1110a243fdf4706b3f48f1d95db1a4f5529b4d41), with 384 dimensions.

## Run against your own index

Use Redis 7 or newer and one or both search engines. Only enable a route for data every authorized caller may read. Search can return complete documents, and a projection limits the response fields without enforcing permissions. The service does not separate tenants.

1. Embed your documents with the same model used for queries. For example, post `{"name":"Reset a forgotten password by email."}` to the private `/v1/vectorEmbeddings/` endpoint. Store the `vector_embedding` array in the document’s `embedding` field.
2. Create an [Atlas vector index](https://www.mongodb.com/docs/atlas/atlas-vector-search/vector-search-type/) on that field or an [Elasticsearch dense vector field](https://www.elastic.co/docs/solutions/search/vector/knn) using cosine similarity and 384 dimensions. See [the fixture setup](scripts/test_stack.py) for executable examples. Allow time for indexing.
3. Start the sidecar and API as shown below. The commands assume a local Redis server on port 6379, a local Elasticsearch server on port 9200 and an existing `docs` index. Adjust the environment for your deployment.

In the first terminal, start the model worker from the project root.

```sh
python3 -m venv .venv
. .venv/bin/activate
python -m pip install -r python_server/requirements.txt
cd python_server
python -m uvicorn app:app --host 127.0.0.1 --port 8000
```

In the second terminal, copy [.env.example](.env.example) to a private `.env`, generate two separate secrets with `openssl rand -hex 32` and set both of them. Set `ELASTICSEARCH_URL=http://127.0.0.1:9200` and `ELASTICSEARCH_INDEX=docs` for the example. Quote values containing shell characters. The API reads exported environment variables. Source only your own trusted file.

```sh
set -a
. ./.env
set +a
./semantic
```

Keep Redis, the embedding endpoint and search servers on a private network. Terminate HTTPS in front of the API and restrict access to token issuance. Both processes serve `GET /healthz` as a liveness check. The model must load before the sidecar starts accepting requests. API liveness does not probe upstream availability.

| Setting | Purpose and default |
| --- | --- |
| `JWT_SECRET` | Required signing secret of at least 32 bytes. |
| `TOKEN_ISSUER_KEY` | Required separate server credential of at least 32 bytes. |
| `MONGODB_URI` | Enables `/v1/mget`. Use a read-only connection for the target collection. |
| `MONGODB_DATABASE`, `MONGODB_COLLECTION` | Default to `semantic` and `vectormap`. |
| `ELASTICSEARCH_URL`, `ELASTICSEARCH_INDEX` | Set both to enable `/v1/eget` on one index. |
| `ELASTICSEARCH_API_KEY` | Optional encoded Elasticsearch API key, sent over HTTPS only. |
| `REDIS_ADDR`, `REDIS_URL` | Default to `localhost:6379`. A `redis://` or `rediss://` URL takes precedence. Use one dedicated database per deployment. |
| `ADDR` | Defaults to `:8001`. The example file binds to `127.0.0.1:8001`. |
| `EMBEDDING_SERVICE_URL` | Defaults to `http://localhost:8000/v1/vectorEmbeddings/`. |
| `TOKEN_TTL`, `REQUEST_TIMEOUT` | Defaults of `15m` and `30s`. Also accept whole seconds. |
| `TOKEN_RPM`, `SEARCH_RPM` | 10 issuance attempts and 60 search attempts per minute per connecting IP. |

## Search and revoke

In a third terminal, load the same issuer credential from your private configuration. Only a trusted issuer should perform the first request.

```sh
. ./.env
API=http://127.0.0.1:8001/v1
TOKEN=$(curl -fsS "$API/generateToken" \
  -H "X-API-Key: $TOKEN_ISSUER_KEY" -H 'Content-Type: application/json' \
  -d '{"email":"user@example.com"}' | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')

curl -fsS --compressed "$API/eget" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"path":"embedding","text":"I forgot my password","project":"title","limit":1}'

# With MongoDB configured, supply the Atlas index name too.
curl -fsS --compressed "$API/mget" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"searchIndex":"vector_index","path":"embedding","text":"I forgot my password","project":"title","limit":1}'

curl -fsS -X POST "$API/revokeToken" -H "Authorization: Bearer $TOKEN"
unset TOKEN TOKEN_ISSUER_KEY
```

Search returns results in similarity order, for example `{"data":[{"_id":"2","title":"Account"}]}`. Both routes accept one JSON object of up to 64 KiB. Supply `text` of 1 to 8192 characters and the vector `path`. A single optional `project` field may use a dotted path. The `limit` defaults to 100 and is capped at 100. Elasticsearch accepts only the configured index, so `searchIndex` can be omitted there.

Revocation returns HTTP 204. Further use of that session returns 403. Missing or invalid credentials return 401, invalid search bodies return 400 and disabled routes return 404. A full budget returns 429 with `Retry-After`. Redis failures return 503 and unavailable search or embedding services return 502.

## Development

```sh
go mod verify
go mod tidy -diff
gofmt -l main.go pkg
go vet ./...
go test -race -coverpkg=./... ./...
go run golang.org/x/vuln/cmd/govulncheck@latest ./...
python -m pip check
(cd python_server && python -m unittest -v)
```

Install `python_server/requirements-test.txt` for tests. On Linux, installing a CPU-only PyTorch wheel before the requirements reduces the download. Once the model is cached, use `HF_HUB_OFFLINE=1` for offline inference. Run `python3 scripts/package.py 1.0.0` from a clean checkout to build both archives, included dependency notices and `SHA256SUMS` in `dist/`.
