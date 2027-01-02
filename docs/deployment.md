# Deployment

For a first install, start with the [quick start](../README.md#quick-start).

## What runs

| Service | What it does |
|---|---|
| `app` | The site, the database, `/api/ingest`, the Signal bridge and the admin CLI. |
| `signal-cli-rest-api` | Third-party. Holds the Signal connection and its credentials. |
| `ollama` | Third-party. Runs the language model that reads questions asked of the bot. |

Only `app` should be reachable from outside. Keep `signal-cli-rest-api`
unpublished: it holds the bot's Signal credentials.

The model needs about 2.5 GB of RAM and a one-time download of about 2 GB, but
no GPU. To go without it, set `SIGNAL_REPLIES=false` and delete the `ollama`
block from `compose.yml`.

If outbound traffic is restricted, `app` needs `https://gravatar.com` for
logins that choose to use their Gravatar. Without it that choice fails with a
message and nothing else is affected.

## Behind a reverse proxy

`app` listens on `:8080` in its container and publishes no ports. Put a proxy
that terminates TLS in front of it, and set
[`TRUSTED_PROXIES`](configuration.md#set-trusted_proxies) to match.

With `caddy-docker-proxy`, add this to the `app` service:

```yaml
    networks:
      - default
      - caddy
    labels:
      caddy: wordle.example.tld
      caddy.reverse_proxy: "{{ upstreams 8080 }}"
```

and this at the top level:

```yaml
networks:
  caddy:
    external: true
```

**Keep `default` in that list**, spelled exactly so. Without it `app` cannot
reach `signal-cli-rest-api`, and no results arrive:

```
dial tcp: lookup signal-cli-rest-api on 127.0.0.11:53: server misbehaving
```

**Let `/events` and `/share/<slug>/events` stream**, or pages will not update
live. Caddy does this as it is. For nginx, set `proxy_buffering off` on those
paths if updates do not arrive. Keep the proxy's read timeout above 25 seconds.

## Images and updates

```sh
docker compose pull && docker compose up -d
```

Images are at `ghcr.io/martinstenrose/wordleland`, for `linux/amd64` and
`linux/arm64`. If the package is private, first `docker login ghcr.io` with a
token that has `read:packages`.

| Tag | Published by |
|---|---|
| `latest`, `1.2.3`, `1.2` | A version tag such as `v1.2.3` |
| `main` | A push to `main` |
| `<branch>` | The Run workflow button on the Actions tab |
| `<commit SHA>` | Any of the above |

Compose follows `latest` for all three services. Tags can be moved or replaced
by whoever controls the registry, so for an immutable deployment pin each image
as `image:tag@sha256:<digest>`. Pinned images get no security fixes until you
update the digest.

In a checkout of this repository, `compose.override.yml` is picked up
automatically and adds local builds. To use only the published images:

```sh
docker compose -f compose.yml up -d
```

## Running a staging instance

Staging has no Signal group, so the `demo` commands fill it with synthetic
players. They refuse to run unless `DEMO_MODE=true`.

Give staging its own project name, so that it never shares a volume with the
real deployment:

```sh
docker compose -p wordleland-staging up -d
```

and its own `.env`, with:

- `DEMO_MODE=true`
- its own `TOTP_KEY` and `APP_URL`
- `ADMIN_EMAIL` and `ADMIN_PASSWORD`, so a rebuilt instance can be logged into
- `SIGNAL_ACCOUNT` and `SIGNAL_GROUP_ID` unset
- `SMTP_*` unset, or pointing at something that delivers to nobody

Use the same `-p wordleland-staging` for these commands:

```sh
# Once, on a fresh database. --seed <N> makes it reproducible.
docker compose -p wordleland-staging exec app /wordleland --as you@example.tld \
  demo seed --players 12 --days 200

# Daily, from cron. Safe to repeat.
docker compose -p wordleland-staging exec app /wordleland --as you@example.tld demo tick

# Start over. Without --apply it only reports what it would delete.
docker compose -p wordleland-staging exec app /wordleland --as you@example.tld demo clear --apply
```

Run `demo clear` before seeding again, or a second roster is added to the
first. It deletes **every** player and their results, but keeps the
administrator and the activity log. `docker compose -p wordleland-staging down
-v` deletes everything.
