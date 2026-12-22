# Finance Hub

Core supplies `DATABASE_URL`, `NATS_URL`, `CORE_URL` and `HOMECORE_MASTER_KEY`. The module listens on `:8085` and expects Core's Ed25519 header on every route except `GET /healthz`. Build from the repository root with `docker build -f modules/finance/Dockerfile .`. The Python worker lives in the image's isolated virtual environment.

## Connections

- The initial synchronization reads 90 days. Subsequent runs overlap the last successful synchronization by five days. `FINANCE_SYNC_INTERVAL_HOURS` defaults to six. A failed or indeterminate bank login stops retries until the user saves fresh credentials. An interrupted worker claim stays blocked and becomes a visible lock after ten minutes.
- The [BLZ directory](internal/fints/banks.json) covers the five Sparkassen from the approved design. Endpoint addresses were checked against [hbci4java bank data](https://github.com/hbci4j/hbci4java/blob/master/src/main/resources/blz.properties). Verify the displayed URL with your bank before entering a PIN. Custom endpoints require public HTTPS on port 443. Only decoupled approvals are supported.
- A session expires after five minutes. `POST /tan-sessions/{id}/resume` accepts no client-provided dialog data. The module reads the authenticated encrypted blob from PostgreSQL.
- PayPal uses the live reporting API with OAuth client credentials. Configure reporting access on the PayPal app. Conversion matching uses linked T02 event pairs and prefers EUR for settlement. Fees are signed cents and deducted once from gross cashflow.
- `POST /import/preview` and `POST /import/commit` take the same JSON object with `account_id`, `format`, base64 `data` and optional `mapping` from field to header name. Preview runs the same reconciliation transaction and rolls it back. Use a destination account per currency. Mapping overrides are saved in the browser.

## Accounting and assistant contracts

- Services require the exact `finance:read_business_feed` grant. `GET /feed/accounts` returns `{"accounts":[...]}`. `GET /feed/transactions` returns `{"transactions":[...],"next_cursor":null}`, up to 100 rows ordered by update time and UUID. Pass a non-null cursor back as `cursor` with the same optional `since` (inclusive ISO timestamp) and `account_id` filters. Upsert by transaction UUID. `GET /feed/transactions/{id}` returns the transaction directly, or 403 for a private row. Linked legs carry reciprocal IDs.
- The assistant uses a normal Core user token for discovery and preview. Execution requires the corresponding single-scope `core.assistant` token, matching user and a consent ID. Core verifies the hash of the result before forwarding it. Pseudonymized search returns only dates, amounts, currency, status and result-local vendor aliases.
- The transactional `finance_outbox` queues SDK envelopes until JetStream acknowledges delivery. The `finance-tagger` durable consumer applies deterministic rules before calling `OLLAMA_URL` with `OLLAMA_MODEL`. Configure a trusted local server. `FINANCE_OLLAMA_ENABLED=false` disables model requests while retaining rules. An unavailable configured model causes delayed redelivery.

## Verification

Run the following inside this module with `GOWORK=off` before workspace wiring. Set `FINANCE_TEST_DATABASE_URL` to disposable PostgreSQL 17 and `FINANCE_TEST_NATS_URL` to an empty disposable JetStream server. Integration tests skip when their backing service variable is absent. The race detector requires a C toolchain.

```sh
go mod tidy
go vet ./...
go build -mod=readonly ./...
go test -race -v ./...
node --check internal/ui/app.js
python -m py_compile workers/fints_worker.py
# With workers/requirements.txt installed in a Python 3.12 virtual environment
python -m unittest discover -s workers -v
```
