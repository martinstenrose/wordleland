# Development

```sh
go build ./...
go test ./...
```

The browser tests need a Chrome on `PATH`, or its path in `WORDLELAND_CHROME`:

```sh
go test -tags browser -run TestBrowser ./internal/web/
```

## Running it locally

```sh
export TOTP_KEY=$(head -c 32 /dev/urandom | base64)   # keep it for as long as the database
export APP_URL=http://localhost:8080
export ADMIN_EMAIL=you@example.tld
export ADMIN_PASSWORD=<12+ characters>
go run ./cmd/wordleland --db ./db.sqlite serve
```

- `APP_URL` must be the address you browse to. Without it, login can fail over
  plain HTTP with what looks like an expired session.
- For another port, add `-port 8099` after `serve` and change `APP_URL` too.
- Global flags (`--db`, `--as`, `--json`) go before the noun.

Two-factor cannot be skipped. To get codes without a phone, use the secret shown
beside the QR code:

```sh
oathtool --totp -b '<SECRET_FROM_ENROLLMENT>'
```

To build the Docker image from a checkout, run `docker compose build`.

## Demo data

```sh
export DEMO_MODE=true
go run ./cmd/wordleland --db ./db.sqlite --as you@example.tld demo seed --players 10 --days 30
go run ./cmd/wordleland --db ./db.sqlite --as you@example.tld demo tick
go run ./cmd/wordleland --db ./db.sqlite --as you@example.tld demo clear --apply
```

What these do is described under
[Running a staging instance](deployment.md#running-a-staging-instance). Delete
`db.sqlite` for a clean slate.
