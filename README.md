# Wordleland

[![CI](https://github.com/martinstenrose/wordleland/actions/workflows/ci.yml/badge.svg)](https://github.com/martinstenrose/wordleland/actions/workflows/ci.yml)
[![Security](https://github.com/martinstenrose/wordleland/actions/workflows/security.yml/badge.svg)](https://github.com/martinstenrose/wordleland/actions/workflows/security.yml)
[![Release](https://github.com/martinstenrose/wordleland/actions/workflows/release.yml/badge.svg)](https://github.com/martinstenrose/wordleland/actions/workflows/release.yml)

Self-hosted Wordle tracker for a group of friends. Results arrive
automatically from a Signal group; manual entry and admin correction are
also supported. The bot can post recaps back to the group and answer
questions about the scores.

It runs as three containers: the app, which owns a SQLite database;
`signal-cli-rest-api`, which holds the Signal connection; and `ollama`, a
small local language model that reads the questions. Signal and the model are
both optional.

## Quick start

```sh
cp .env.example .env      # then fill it in
docker compose pull       # or `docker compose build` to build locally
docker compose up -d
```

In `.env`, `TOTP_KEY` is required: `head -c 32 /dev/urandom | base64`. Back it
up, since losing it means everyone enrols in two-factor again. Set
`ADMIN_EMAIL` and `ADMIN_PASSWORD` (at least 12 characters) too, and the first
administrator is created on startup. Sign in; two-factor enrolment is
mandatory for admins and happens immediately. Those two variables act only
when no user exists at all, so leaving them in `.env` is harmless.

The app publishes no ports. Put a reverse proxy that terminates TLS in front
of `app:8080`, and set `TRUSTED_PROXIES` to its address range. See
[Behind a reverse proxy](docs/deployment.md#behind-a-reverse-proxy).

Then [connect Signal](docs/signal.md#connecting-signal),
[import any history](docs/administration.md#importing-history) and
[claim the players](docs/administration.md#onboarding-a-player) as their
results arrive.

## Documentation

| | |
|---|---|
| [Configuration](docs/configuration.md) | Every environment variable |
| [Deployment](docs/deployment.md) | The containers, reverse proxy, images and updates, a staging instance |
| [Signal](docs/signal.md) | Connecting the bot, what it posts, the questions it answers |
| [Administration](docs/administration.md) | Players, the admin CLI, corrections, importing history |
| [Monitoring](docs/monitoring.md) | Health checks, diagnostics, and what to do when results go missing |
| [Development](docs/development.md) | Building, testing and running locally |
| [Decisions](docs/decisions.md) | Why things are the way they are; it wins wherever another document disagrees |

## Contributing

Branch naming, commit messages and how a pull request's history should
look are in [CONTRIBUTING.md](CONTRIBUTING.md).
