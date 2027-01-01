# Administration

## In the browser

- **Players** (`/admin/players`): change a player's name, slug, linked login and
  whether they are still in the group. Players are retired rather than deleted,
  which keeps their history. Changing a slug breaks links to that player's page.
- **Results:** open the day's Puzzle page and press "Edit day" to add, correct
  or remove a result. Players with a linked login can add or correct their own
  there.

Changes are recorded in the activity log.

## The admin CLI

```sh
docker compose exec app /wordleland <noun> <verb> [flags]
```

Use the full path; the image has no shell. `/wordleland help` lists every
command.

Commands that write need an acting admin: `ADMIN_EMAIL` in the environment, or
`--as <address>` before the noun.

```sh
# Players.
docker compose exec app /wordleland player add --name "Martin"
docker compose exec app /wordleland player list
docker compose exec app /wordleland player update --player martin --active=false

# Results. A value entered by hand wins over anything from Signal.
# --grid is optional: one row per guess, g green, y yellow, n neither.
docker compose exec app /wordleland results set --player martin --puzzle 1893 --guesses 4 --hard-mode
docker compose exec app /wordleland results set --player martin --puzzle 1893 --guesses 3 --grid nynny/ggnyn/ggggg
docker compose exec app /wordleland results unset --player martin --puzzle 1893

# The read-only share link.
docker compose exec app /wordleland slug show
docker compose exec app /wordleland slug rotate

# The activity log.
docker compose exec app /wordleland activity list --kind users --limit 20
docker compose exec app /wordleland activity show --id 42

# A token for posting to /api/ingest. Shown once. The Signal bridge needs none.
docker compose exec app /wordleland token create --label scripts
```

Anyone with the share link can view the board without signing in. The link
also appears in the app's and the proxy's access logs, so rotate it if it leaks.

For scripts, put `--json` before the noun. It works with every `list`, and with
`identity pending`, `activity show`, `slug show` and `diagnostics`:

```sh
docker compose exec -T app /wordleland --json player list | jq -r '.[].slug'
```

`activity list` stops at its `--limit`, and the JSON does not say when there
was more.

## Onboarding a player

Results from an unknown Signal sender are held until you say who they are:

```sh
# Who is waiting.
docker compose exec app /wordleland identity pending

# Claim them for an existing player. Drop --dry-run to do it.
docker compose exec app /wordleland identity claim \
  --player martin --source signal --external-id <uuid> --dry-run
```

Claiming files everything that was held.

If a sender was claimed for the wrong player:

```sh
docker compose exec app /wordleland identity list
docker compose exec app /wordleland identity reassign \
  --source signal --external-id <uuid> --player other-player --move-results --dry-run
```

`--move-results` also moves the results that sender posted. It leaves results
entered by hand, and reports any it skips because the new player already has
one for that puzzle. Results too old to be traced to a sender are reported as
untracked; move those with `results set`.

## Importing history

```sh
docker compose cp results.csv app:/tmp/results.csv
docker compose exec app /wordleland --as you@example.tld backfill \
  --file /tmp/results.csv --dry-run
```

The file has the columns `Date,Wordle` and then one per player, headed by the
player's slug. Cells are `1`–`6` or `X`, with a trailing `*` for hard mode, or
empty for not played. Every player is imported as active.

If the headers are not slugs, or someone has left the group, add `--mapping
/tmp/mapping.csv`, copied in the same way. Its columns are
`column_header,player_slug,active`, and it must match the results file's player
columns exactly.

Running an import with a mapping again resets who is active to what the mapping
says, which can bring back players retired since.
