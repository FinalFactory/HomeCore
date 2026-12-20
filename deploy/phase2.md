# Calendar, mail sorting and private HTTPS

Use Go 1.27.4 or newer for the workspace. From this directory, copy the example
environment to a private `.env`, generate independent values for the master key, internal secret and database
password, and set `OLLAMA_URL` to a trusted machine. Run
`docker compose up -d --build`. The classifier starts on local Ollama. Core
keeps JetStream events for seven days, including jobs awaiting a sleeping PC.

Only expose Core to clients. The modules rely on the internal network and
Core's proxy at `/m/<module-id>` for signed, audience-specific identity and role
claims. Only Core and the sorter receive `HOMECORE_INTERNAL_SECRET`. The sorter
exchanges it for a short-lived Mail token and publishes results through JetStream.
Core stores proposals and Mail adds `needs-review` to suspicious messages.
Calendar checks approved actions on receipt, at startup and every five minutes.
Deleting an event preserves the approval receipt.

Mail initially imports `MAIL_INITIAL_SYNC_DAYS` days (default 30). Historical
messages bypass classification. Keep the existing master key during upgrades.
Mail re-encrypts old credentials on startup. Back up the database first and
ensure existing mail blob and Tailscale state volumes are writable by UID 10001.

## Optional Docker management

The default stack has no Docker socket access. For deployments needing Docker
management, define a `docker-socket-proxy` profile in a local Compose override.
Mount the host socket only in the proxy, isolate its listener on a private
network shared with Core, and allow only the API operations required. Use a
Unix socket relay on a dedicated volume for Core's `HOMECORE_DOCKER_SOCK`.
Start the override with `docker compose --profile docker-socket-proxy up -d`.
Never publish the proxy port to the host.

## Mail sorter

`GET /m/core.llm-sorter/status` shows the configured destinations, consumer
state and counters. `GET /m/core.llm-sorter/config` reads the saved settings.
An admin can switch providers with `PUT /m/core.llm-sorter/config`.
For local classification use the following body.

```json
{"provider":"ollama","model":"qwen2.5:7b"}
```

Cloud classification sends plaintext email, including queued messages, to
`OPENAI_BASE_URL`. Configure the key through `LLM_API_KEY` and supply the
provider's model ID. The settings API accepts only the operator-configured
destination for each provider.

```json
{"provider":"openai","model":"your-model-id","privacy_warning_acknowledged":true}
```

`POST /m/core.llm-sorter/classify` accepts `subject`, `body` and `body_html`
for a test without publishing events or creating proposals.

## Calendar

Under `/m/core.calendar`, list or create calendars at `/calendars` and events at
`/events`. Calendars take a name and optional hex color. Events default to the
personal calendar. Supply an optional `calendar_id`, `description` and `location`
alongside the required fields.

```json
{"title":"Visit","start_iso":"2027-01-03T11:00:00Z","end_iso":"2027-01-03T12:00:00Z"}
```

Use `PATCH` or `DELETE` on `/events/{id}`. Both `GET /events` and
`GET /export.ics` accept `calendar_id`, `from` and `to`. Dates are UTC midnight
or RFC 3339 timestamps. The range includes overlapping events and excludes
events ending at the lower bound or starting at the upper bound. Export is
a read-only iCalendar feed. Core global search uses `GET /search?q=...`.

## Optional Tailscale

Enable MagicDNS and HTTPS on the tailnet. Start with
`docker compose --profile tailscale up -d --build`. A blank
`TAILSCALE_AUTH_KEY` leaves the node in standby. An admin can provide
`{"auth_key":"..."}` to `POST /m/core.tailscale/configure` and check
`GET /m/core.tailscale/status` for the private URL. `POST /m/core.tailscale/disconnect`
stops the current node. Node identity persists in the `ts_state` volume.
The request key is in memory only. An environment key enables startup again
after a restart. Disconnecting does not revoke a key or delete the tailnet device.

## Verification

Run `go test -v ./...` inside each new module. Set
`HOMECORE_TEST_DATABASE_URL` to a disposable PostgreSQL database to include
the storage tests. The account must be able to create a schema and install
`pg_trgm`. Provider and proxy tests use local fixtures and require no live keys.
