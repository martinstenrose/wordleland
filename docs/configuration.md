# Configuration

Copy `.env.example` to `.env` and fill it in. `.env` is gitignored.

## App

| Variable | Required | Meaning |
|---|---|---|
| `TOTP_KEY` | yes | 32 bytes, base64: `head -c 32 /dev/urandom \| base64`. Encrypts every TOTP secret. See [below](#keep-totp_key-safe). |
| `TRUSTED_PROXIES` | in practice | CIDRs of the reverse proxy. See [below](#set-trusted_proxies). |
| `APP_URL` | when SMTP is set | Public origin, no path. Emailed links are built from it. |
| `TZ` | no | Default `Europe/Stockholm`. Decides which day a puzzle belongs to, so a wrong value shifts dates without any error. |
| `ADMIN_EMAIL` / `ADMIN_PASSWORD` | no | Creates the first administrator on a fresh database. Set both; at least 12 characters. Ignored once any user exists. |
| `SMTP_*` | no | Without it, password reset by email is unavailable and everything else works. |
| `PENDING_RETENTION` | no | How long unclaimed results are held. Empty means indefinitely. Swept every 15 minutes. |
| `LOG_LEVEL` | no | `debug`, `info` (default), `warn` or `error`. Anything else fails at boot. |
| `DEMO_MODE` | no | Arms the `demo` command, which generates and deletes players. Only for [staging](deployment.md#running-a-staging-instance); never `true` on the instance the group uses. |

`debug` logs every message that arrived and why it was or was not forwarded,
which helps when the bridge looks idle. No level logs phone numbers or
message text.

In a container the database is always `/data/db.sqlite` and the port `:8080`.
Outside one, use `--db <path>` and `serve -port <n>`.

For SMTP, use a relay that offers STARTTLS (normally port 587); otherwise mail
is sent unencrypted. Turn off the relay's open and click tracking, which tends
to trigger spam filters.

## Signal bridge

Set `SIGNAL_ACCOUNT` and `SIGNAL_GROUP_ID` together, or leave both unset to run
without Signal. One without the other is refused. See [signal.md](signal.md)
for how to get them and what the bot does.

| Variable | Default | Meaning |
|---|---|---|
| `SIGNAL_ACCOUNT` | | The number the bot receives on, with the leading `+`, as `/v1/accounts` reports it. **Quote it in YAML**, or the `+` is lost and the bridge connects but receives nothing. |
| `SIGNAL_GROUP_ID` | | The bare base64 **`internal_id`** from `GET /v1/groups`, not the `group.<base64>` value called `id`, which is refused at boot. |
| `SIGNAL_ANNOUNCE_DAYS` | `true` | Post the day's recap. |
| `SIGNAL_ANNOUNCE_WEEKS` | `true` | Post the week's recap. |
| `SIGNAL_ANNOUNCE_MONTHS` | `true` | Post the month's winner, and the year's after December's. |
| `SIGNAL_REPLIES` | `true` | Answer messages that mention the bot. When `false`, the `ollama` container is not needed. |
| `SIGNAL_LOCALE` | `en` | Language of everything the bot writes. One for the whole group. |
| `LLM_MODEL` | `qwen2.5:3b` | Ollama name of the model that reads questions, pulled if missing. Larger models answer better and slower; on a CPU, 3B answers in seconds. |

`SIGNAL_API_URL` and `LLM_URL` only need setting outside compose. They default
to `http://signal-cli-rest-api:8080` and `http://ollama:11434`.

The bridge needs no ingest token. Those are for other clients of `/api/ingest`.

## Set `TRUSTED_PROXIES`

Without it, every visitor appears to come from the proxy's address, so ten
failed logins by anyone lock everyone out for fifteen minutes.

List the ranges the proxy is on, comma-separated. On a dual-stack network
include both IPv4 and IPv6:

```
TRUSTED_PROXIES=172.18.0.0/16,fd00:1234:5678:9abc::/64
```

Print them with:

```sh
docker network inspect <network> --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}'
```

`172.16.0.0/12` covers Docker's default bridge range. **Do not trust every
address**: that has the same effect as leaving it empty.

## Keep `TOTP_KEY` safe

Back it up. If it is lost or changed, every enrolled user must be reset with
`user reset-2fa` and enrol again. If you want to rotate it, do so before anyone
enrols.
