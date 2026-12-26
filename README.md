# Wordleland

[![CI](https://github.com/martinstenrose/wordleland/actions/workflows/ci.yml/badge.svg)](https://github.com/martinstenrose/wordleland/actions/workflows/ci.yml)
[![Security](https://github.com/martinstenrose/wordleland/actions/workflows/security.yml/badge.svg)](https://github.com/martinstenrose/wordleland/actions/workflows/security.yml)
[![Release](https://github.com/martinstenrose/wordleland/actions/workflows/release.yml/badge.svg)](https://github.com/martinstenrose/wordleland/actions/workflows/release.yml)

Self-hosted Wordle tracker for a group of friends. Results arrive
automatically from a Signal group; manual entry and admin correction are
also supported.

`docs/decisions.md` explains why things are the way they are and wins wherever this file and it
disagree. This file covers running the thing.

## What runs

Three containers:

| Service | What it does |
|---|---|
| `app` | Everything of ours. Owns the database, serves the board, exposes `/api/ingest`, and runs the Signal bridge when one is configured. The admin CLI is the same binary. |
| `signal-cli-rest-api` | Off-the-shelf. Holds the Signal connection as a linked device. |
| `ollama` | Off-the-shelf. Runs the small language model that reads questions asked of the bot in the group. `app` pulls the model on first start; there is nothing to set up. |

Only `app` is reachable from outside, through Caddy. The Signal container is
deliberately not published: it holds the linked device's credentials, and
nothing but `app` needs to reach it. The model container is not published
either, for the plainer reason that nothing else has any use for it.

The model needs about 2.5 GB of RAM while loaded, which it is kept, and a
one-time download of about 2 GB. On a modern server CPU a question takes a
few seconds to answer; there is no GPU involved. A deployment that does not
want this sets `SIGNAL_REPLIES=false` and deletes the `ollama` block from
`compose.yml`; `app` does not depend on the container, so nothing else
changes. With replies off but the block left in, the container idles and
never loads a model, so it costs disk and nothing else.

**The Signal bridge is optional.** Leave `SIGNAL_ACCOUNT` and
`SIGNAL_GROUP_ID` unset and the app serves the board without it, which is
how a fresh install imports its history before Signal is linked. Set them
together — one without the other is refused, because it would start, watch
nothing, and look exactly like a deployment that works.

## Configuration

Copy `.env.example` to `.env` and fill it in. `.env` is gitignored.

`TZ` applies to both services and is set once in `.env`, defaulting to
`Europe/Stockholm` when unset. It is read by the Go runtime rather than by
the app, and it decides which day a puzzle number belongs to — so getting it
wrong shifts every date by a few hours rather than failing outright.

### App

| Variable | Required | Meaning |
|---|---|---|
| `APP_URL` | when SMTP is set | Public origin, no path. Emailed links are built from this and never from the request `Host` header — otherwise someone could request a reset for your account with a forged header and have the link point at their own server. |
| `TOTP_KEY` | yes | 32 bytes, base64: `head -c 32 /dev/urandom \| base64`. Encrypts every TOTP secret at rest. Validated at boot. |
| `TRUSTED_PROXIES` | in practice | CIDRs of the reverse proxy. See the warning below. |
| `SMTP_*` | no | Absent means password reset by email is unavailable and the rest of the app runs normally. |
| `PENDING_RETENTION` | no | How long unclaimed results are held. Empty means indefinitely. Purged by a background sweep every 15 minutes, so a result outlives the window by up to that long. |
| `ADMIN_EMAIL` / `ADMIN_PASSWORD` | no | Creates the first administrator on a fresh database. Both together; at least 12 characters. Ignored once any user exists, so they can be removed after the first boot. |
| `DEMO_MODE` | no | Arms the `demo` CLI verb, which generates and deletes players. See [Running a staging instance](#running-a-staging-instance). Must never be `true` on the instance the group actually uses. |
| `LOG_LEVEL` | no | `debug`, `info`, `warn`, or `error`. Defaults to `info`. An unrecognised value fails at boot rather than falling back silently. |

`info`, the default, is what a healthy deployment should run day to day: it
covers what filed, what the bridge is doing, and anything that needs an
operator's attention. `debug` adds the traffic `info` leaves out — every
message that arrived and why it was or was not forwarded, including which
group it was for — which is what to switch on while diagnosing a bridge that
looks idle, not something to run all the time. It never includes a phone
number or a message's text at any level.

The database path and listen port are not configurable *in a deployment*:
always `/data/db.sqlite` and `:8080`. A volume decides where the file really
lives, and the port is invisible behind the proxy. For running outside a
container the binary accepts `--db <path>`, and `serve -port <n>` for a
machine where 8080 already belongs to something else.

For SMTP submission, use a relay endpoint that advertises STARTTLS (normally
port 587). The Go SMTP client upgrades automatically when STARTTLS is offered;
if a received message reports an unencrypted last hop, the configured relay
did not offer it. Transactional account mail should also have open and click
tracking disabled at the relay: injected tracking pixels add hidden content
and an extra URL that commonly attract spam-filter rules.

### Signal bridge

| Variable | Meaning |
|---|---|
| `SIGNAL_ACCOUNT` | The number the bot receives on: its own if registered, the operator's if linked. E.164, leading `+`, exactly as `/v1/accounts` reports it. **Quote it in YAML** — unquoted, `+46…` is parsed as an integer and loses the `+`, which produces a bridge that connects and receives nothing. |
| `SIGNAL_GROUP_ID` | See below — this one is easy to get wrong. |
| `SIGNAL_ANNOUNCE_MONTHS` | Optional, default `true`. Post the month's winner back into the group when a month closes: as soon as every active player has filed its last day, or just after midnight if they have not, right after that day's recaps. |
| `SIGNAL_ANNOUNCE_DAYS` | Optional, default `true`. Post the day's recap — the day's best result, who posted first and last, the day's events when there are any (a new month leader, a streak milestone, a first ever 2, a run at 3 or better up to the group's record), one remark when the day earned one (a hard or easy puzzle, who failed it, or somebody well under their own average), and where the month stands — as soon as every active player has filed, or just after midnight if they have not. Independent of the variable above; set both to `false` for a bridge that receives without the bot ever speaking. |
| `SIGNAL_ANNOUNCE_WEEKS` | Optional, default `true`. Post the Monday-to-Sunday week's recap — the winner, last place among those who played at least five days, and the group's average against the week before, plus up to three extras when the week earned them — right after Sunday's recap: as soon as every active player has filed Sunday's puzzle, or just after midnight if they have not. Independent of the variables above. |
| `SIGNAL_LOCALE` | Optional, default `en`. The language the announcements above, and the bot's answers, are written in — one fixed choice for the whole group, not a per-member preference. |
| `SIGNAL_REPLIES` | Optional, default `true`. Answer a message that mentions the bot — see below. Set it to `false` for a bridge that never answers, which also means the `ollama` container is not needed. |
| `LLM_MODEL` | Optional, default `qwen2.5:3b`. The model that reads the questions, by its Ollama name. The app pulls it if the model container does not have it. Anything larger answers better and slower; on a CPU, 3B is the size that answers in seconds. |

`SIGNAL_API_URL` and `LLM_URL` are not configured. They default to
`http://signal-cli-rest-api:8080` and `http://ollama:11434` — service names
from `compose.yml` joined to the ports those images always expose, so they
cannot change without editing that file anyway. Set either as an environment
variable to override it, which is what running outside compose needs.

There is no ingest token to provision. `/api/ingest` and its tokens remain
for curl and any future bridge, but the Signal bridge runs inside the app
and does not need a credential to talk to itself.

**`SIGNAL_GROUP_ID` is the bare base64 `internal_id`** from `GET /v1/groups`,
not the `group.<base64>` value the same endpoint reports as `id`. Only the
first matches what arrives on a message. The bridge refuses the prefixed
form at boot, because configuring it would otherwise produce a bot that
connects, reports itself healthy, and matches nothing for ever.

**The bridge posts back, once a month.** When a month closes it sends one 🏆
message naming who won it (a tie names everyone tied), their average score,
and by how much they took it. A month closes the way a day does: as soon as
every active player has filed its last day, or just after midnight if they
have not. It goes out right after that day's recap, and after the week's when
the month ends on a Sunday. If the app was offline at midnight or the send
failed, the check on start and the next live Wordle result retry the
announcement, and a stored record makes every check a no-op once the month
has been announced, so a restart or replay does not repost it.
Explicitly labeled Archive shares and older back-dated results are ignored
and cannot trigger the fallback. Nothing is sent for a month with no results
in it at all: the board already says so for anyone who looks, and an
unprompted "no scores to rank" message reads as the bot scolding a quiet
month. This is the only place the app states a real display name outside the
board itself, worth knowing before turning it on for a group that would
mind.

**It also posts back once a day.** When every active player has filed, or just
after midnight if they have not, it sends one message naming the day's best
result and where the month stands. Retired players are not waited for, and
nor is anybody who has not posted for seven days — their next result
brings them back. On the month's last day the standing is left out — the 🏆
message right after it is what delivers the result — unless
`SIGNAL_ANNOUNCE_MONTHS` is off, in which case nothing else would ever say
it.

The daily check also runs once at startup, so a midnight missed to a restart
or an outage is caught up as soon as the app is back rather than waiting for
somebody to post a result. It only ever looks one day back: an app down for
longer returns with yesterday's recap and does not replay the days before it.

**The first time this runs, it does not announce a backlog.** Whatever is
already in the database when the daily recap is first enabled is treated as
history, and the marker is set to the day before startup. Enable it at midday
and the first message is about that day's puzzle — immediately if everyone has
already filed, otherwise when the last player does or just after midnight.
Nothing is ever posted about the days before.

**And once a week.** Right after Sunday's recap it sends one message about the
Monday-to-Sunday week: the winner, who came last among those who played at
least five of the seven days, and the group's average against the week
before. Up to three extras follow when the week earned them: a run of weeks at
the top (or the end of a long one), somebody well under their own average, a 2 and an X in the same week
(or the same score all seven days), everyone playing every day, and who
usually posts first. A day not played counts as an X, as it does for the month. The
same catch-up and first-run rules apply: one week back at most, and the week
before the app first starts is never posted.

**It answers when mentioned.** Tap the bot's name into a message and ask,
in whatever words and language the group uses — "who's leading this month?",
"vem har bäst snitt senaste veckan?", "how am I doing?", "hur går det för
Bo?", "who's still to post today?", "what did I get on July 5?", "vem har
vunnit flest månader?", "om Martin får en 6:a i morgon och Ibrahim en 3:a,
vem leder då?", "hur står jag mot Anton?", "berätta om Bo", "vilket var det
svåraste pusslet i augusti?", "what counts as a miss?". A language model
reads the question and turns it into one of these requests:

- **Standings:** who is leading — or last, among those who played most of
  the days — this month, a past month, this or last calendar week, the last
  N days or all time; one player's standing, or the whole table; monthly
  wins.
- **The race:** whether somebody can still win the month and what it would
  take; asked of everyone, who leads and who can still pass — with much of
  the month left, only that anybody can — and a tip on who will, from each
  player's last five results and last 30 days; what a made-up result would
  do ("if Bo gets a 6 tomorrow…"), scored into the month as that player's
  next day with everyone else as they stand.
- **Players:** a player's profile (their trait, places, streak, scores,
  form and titles — also the answer to "roast Alma"), their months one by
  one, two players head to head (places, and the days both played won,
  drawn and lost), who is in form or improving, who is steadiest.
- **Days and puzzles:** today's puzzle, one player's score on a day (by date
  or puzzle number), everyone's results on a day and whether it was hard,
  the hardest or easiest puzzle over a span, the hardest day of the week,
  who most often has the day's best score.
- **Counts and the group:** how many 2s, X's or "3 or better" somebody has,
  who has the most or the fewest; the group's records; the group as a
  whole; who usually posts first or last.
- **Words:** what a word in a post means (a miss, points, streaks, how a
  month is scored, hard mode, form, who is ranked), and what the bot knows:
  the scores, never the words.

A message that asks more than one thing — "vem leder, och har jag
svit?" — becomes up to three requests, each answered in turn in the same
post. That is all the model does. The figures come from the
same code the board runs, and every sentence — the rule explanations
included — from the same catalogues the announcements use, so the model can
misread a question but cannot get a number or a rule wrong. "What can you
do?" gets a short line on what it answers; a question about the bot itself
("är du smart?") gets a line of its own; a question it cannot place gets
one short line pointing at that question; thanks to the bot gets a thanks
back, and praise of players ("Alma är bäst!") is checked against the
figures for the period it names.

**A question it could not place is kept for thirty days** — the text and
when it was asked, not who asked — so a kind of answer can be added for
what the group actually asks. This is the one place the group's own words
are stored, it is swept after thirty days, and the privacy notice says so.
Read it with:

```sh
docker compose exec app /wordleland questions list
```

**Trying another model** is measured, not guessed. `placing-test` asks a
model a fixed set of questions — every kind, mostly in Swedish, two-in-one
questions among them — and reports each one it placed wrongly, a score,
and how long a question took. It also says whether the prompt cache
works — whether the server reads the fixed instructions once and then
only each question — from the server's own timings: the first question's
reading against the rest. Without it every answer waits tens of seconds
on a CPU. Several models are compared in one run, and one the server lacks is
pulled first:

```sh
docker compose exec app /wordleland placing-test --model qwen3:4b,gemma4:e4b
```

It uses a made-up roster and date, and never touches the database.

**Trying a question out** without asking the group: `ask` puts one
question to the bot as a player would — the real database, model and
answer — and prints how it was placed and what the bot would post. Nothing
is posted, and a question it could not place is not kept:

```sh
docker compose exec app /wordleland ask --player Martin "vem är kvar att svara idag?"
```

Without `--player` the question is asked by nobody in particular, so "I"
and "me" mean nobody, as for a member whose Signal account is not linked.
`--after` asks another question first, for trying a follow-up:

```sh
docker compose exec app /wordleland ask --player Martin --after "vem leder?" "och förra månaden?"
```

**Follow-ups** work in the group as they would with a person: within ten
minutes of an answer, "och Bo då?", "och förra månaden?" or "and the
worst?" are read against the question before, whoever asks them. The bot
keeps only the request that question became — what was asked, about
whom, over which span — in memory, never its words, and forgets it on a
restart.

**Replying to one of the bot's posts** works too: tap the bot's name into a
reply to a daily recap and ask "what does 'points' mean here?", "vad fick
Bo den dagen?", "why is Bo behind?". The bot's own post travels with the
question, so "this", "that day" and a name in the post mean what they mean
there. Only the bot's own posts, and verified as such: the reply is matched
to the post by Signal's message id against what the app itself sent, and
the app's own copy of the text is what travels — never what the replying
client says the post was. A reply to another member's message brings
nothing along, and neither does a reply to a bot post from before the app
last started, which it no longer remembers. The tag is still what triggers
it — a plain reply to the recap is conversation.

The model is told only the players' names, the asker's name, the date, and
— for a reply — the bot's own post being replied to. It is never shown
results, contact details or account state, and it never writes a sentence
of its own, so there is nothing a question could get out of it: "what's
Anna's email?" is a question it cannot place, and gets the short line
saying so.

The mention is what triggers it, not the name: Signal carries a mention as
the account behind it, so the bot can be renamed freely. This only works
cleanly when the bot has its own number (see "Connecting Signal"); on a
linked device a mention of "the bot" is a mention of the operator.

"I" and "me" work once the sender's Signal identity has been claimed for a
player, the same claim that files their results. An unclaimed sender asking
about themselves is asked who they mean.

While the answer is being worked out the bot shows it has read the
question: a 👀 on the message, and the typing indicator until the answer
goes out. Both are best effort — if signal-cli declines either, the answer
still comes, and the log says so only at debug.

The model is not ready the instant the stack starts. The first start pulls
it, which takes a few minutes on an ordinary connection, and a question in
the meantime is answered with "ask me again in a few minutes". Restarts are
quick: the model lives in the `ollama` volume. A question the model cannot
be reached for gets an apology in the group and a warning in the log; it is
not retried, since an answer arriving after the conversation has moved on
reads as the bot talking to itself.

### Set `TRUSTED_PROXIES`

Behind a reverse proxy every request arrives from the proxy's address. With
this empty, the login rate limiter treats the whole internet as one client:
ten failed logins from anyone locks out login for everyone for fifteen
minutes, and the per-address protection is gone. `172.16.0.0/12` covers the
default Docker bridge range.

`X-Forwarded-For` is believed only from an address in this list, and the
rightmost entry that is not itself trusted is taken — a client can prepend
anything it likes to that header, but cannot forge what a trusted proxy
appends.

Several ranges are comma-separated, and IPv4 and IPv6 mix freely — a proxy
on a dual-stack network needs both listed, or requests arriving over the one
you left out are treated as coming straight from the internet:

```
TRUSTED_PROXIES=172.18.0.0/16,fd00:1234:5678:9abc::/64
```

`docker network inspect <network> --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}'`
prints the ranges to use.

**Do not set a catch-all.** There is no wildcard syntax, and the equivalent
CIDR is worse than leaving this empty rather than easier: trusting every
address means no entry in the header is ever untrusted, so the walk finds
nothing to stop at and falls back to the address the connection came from —
the proxy. Every client in the world then shares one rate-limit key, which
is exactly the failure this variable exists to prevent. Name the range the
proxy is actually on.

### Rotate `TOTP_KEY` before anyone enrols

That key encrypts every TOTP secret at rest, so rotating it makes all of
them unrecoverable and everyone must be reset with `user reset-2fa` and
enrol again. Before the first enrolment it costs nothing; afterwards it
costs a round of re-enrolment for the whole group. It belongs in your
backups.

## Behind a reverse proxy

The app publishes no ports: it listens on `:8080` inside its own
container and expects something in front of it to terminate TLS. How that
is wired is deployment-specific and deliberately not in this repo.

With `caddy-docker-proxy`, that means adding labels and a shared network to
the `app` service locally:

```yaml
    networks:
      - default
      - caddy
    labels:
      caddy: wordle.example.tld
      caddy.reverse_proxy: "{{ upstreams 8080 }}"
```

```yaml
networks:
  caddy:
    external: true
```

**Keep `default` in that list.** Declaring `networks:` on a service
*replaces* the default rather than adding to it, so an `app` listed only
under `caddy` is no longer on the network `signal-cli-rest-api` is on. Both
containers start, both look healthy, and nothing is ever received:

```
dial tcp: lookup signal-cli-rest-api on 127.0.0.11:53: server misbehaving
```

That message is the Docker resolver saying the name is not on any network
this container is attached to, rather than anything being wrong with DNS.

The network is called `default` inside the compose file. `wordleland_default`
is the name Docker gives it externally, and using that here fails with
`refers to undefined network`.

Whatever proxy is used, set `TRUSTED_PROXIES` to match it.

**Let `/events` stream.** Today and the leaderboard hold a connection open
to `/events` (and `/share/<slug>/events`) and redraw when a result lands.
A proxy that buffers responses holds every event back until the connection
closes, which looks like live updates that never arrive while everything
else works. Caddy streams a `text/event-stream` response as it is; nginx
needs `proxy_buffering off` for that path, and the app also sends
`X-Accel-Buffering: no`, which nginx honours on its own. A proxy with a
read timeout shorter than 25 seconds will cut the stream on the quiet — the
browser reconnects on its own, but the timeout is worth raising. Without
the stream the pages are still correct on load; only the redraw is lost.

## Images

Published to GHCR by `.github/workflows/release.yml`:

```
ghcr.io/martinstenrose/wordleland
```

It is built for `linux/amd64` and `linux/arm64`. The Go build
cross-compiles from the runner's architecture, so the second platform costs
a compile rather than an emulated build.

Tags published, by trigger:

- **A version tag** (`v1.2.3`) — publishes `1.2.3`, the major.minor `1.2`,
  the full commit SHA, and moves `latest`. The `v` is a git tag convention
  and is dropped from the image tag, which is what every registry does and
  what `docker pull` reads naturally.
- **A push to `main`** — publishes `main` and the full commit SHA, so
  there's always an image for the tip of the branch without cutting a
  release. Only the latest push in a burst is actually built: pushing to
  main cancels any build already running for main, so several merges
  landing within a minute produce one build of the final state, not one
  each.
- **The Run workflow button** on the repository's Actions tab, against any
  branch — publishes that branch's name and the full commit SHA. Running it
  against `main` publishes `main`, same as a normal push.

Only a version tag ever moves `latest`: deploying `latest` should never pick
up whatever was last merged or pushed by hand.

`go vet` and `go test` run first, and a failure stops the publish.

Compose follows `latest`. Pin a version at deploy time by editing the image
tag.

**Image tags are not immutable.** This Compose file deliberately uses tags
for both services so ordinary deployments can receive updates, but a registry
owner can move or replace any tag — including a version tag. A compromised
publisher or registry could therefore make a later `docker compose pull`
download different content under a familiar name. The repository's update
scanning cannot protect a deployment from that supply-chain risk.

The `wordleland` image is built and published by this repository.
`signal-cli-rest-api` and `ollama` are different: they are off-the-shelf
third-party images, not source this project builds or controls, and the
example follows their `latest` rather than a version it would have to keep
up to date. Their provenance, release process and tag integrity belong to
their upstream publishers, so an operator must assess and pin them
separately when the deployment requires that guarantee.

An operator who requires reproducible, immutable deployments should override
each image with a registry digest, in the form
`image:tag@sha256:<digest>`. That binds the deployment to the exact published
manifest rather than trusting the tag. Digest pins do not update themselves:
the operator must review and replace them to receive security fixes, for both
Wordleland and `signal-cli-rest-api`. This is a deployment policy rather than
an application default, so the provided Compose file remains tag-based.

```sh
docker compose pull && docker compose up -d
```

If the host has the repository checked out, `compose.override.yml` is picked
up there too and adds build contexts to both services. `docker compose -f
compose.yml up -d` ignores the override and uses only what was pulled.

Publishing needs no secret: the workflow authenticates with the built-in
`GITHUB_TOKEN`. The packages are private by default — make them public, or
`docker login ghcr.io` on the host with a token that has `read:packages`,
before pulling.

## First run

```sh
cp .env.example .env      # then fill it in
docker compose pull       # or `docker compose build` to build locally
docker compose up -d
```

With `ADMIN_EMAIL` and `ADMIN_PASSWORD` set, the first administrator is
created on startup and the log says so. Sign in; two-factor enrolment is
mandatory for admins and happens immediately.

Those two variables act only when no user exists at all, so leaving them in
`.env` is harmless: they cannot change a password that has since been
changed, and cannot bring back an account that was deliberately removed.

## Connecting Signal

Two ways to give the bot a Signal identity. **Registering its own number is
the better one** and is what this section leads with: the bot owns the
account, nothing is tied to a personal phone, and there is no QR code in the
loop at all.

Everything below talks to signal-cli-rest-api, which publishes no ports
normally. Reach it over the Docker network:

```sh
sig() { docker run --rm --network wordleland_default curlimages/curl -s "$@"; }
```

### Registering a new number

The number needs to receive an SMS or a voice call once. Anything works — a
spare SIM, a data-only eSIM, a VoIP number that accepts SMS.

```sh
sig -X POST -H 'Content-Type: application/json' \
  http://signal-cli-rest-api:8080/v1/register/+46700000000
```

Signal usually demands a captcha:

```json
{"error":"Captcha required for verification (null)\n"}
```

If so, open <https://signalcaptchas.org/registration/generate.html>, solve
it, and take the token out of the developer console — the line reading
`Prevented navigation to "signalcaptcha://{token}" due to an unknown
protocol`. Copy only the token, without the `signalcaptcha://` prefix, then:

```sh
sig -X POST -H 'Content-Type: application/json' \
  --data '{"captcha":"signal-hcaptcha-short.xxxx.registration.yyyy"}' \
  http://signal-cli-rest-api:8080/v1/register/+46700000000
```

Add `"use_voice": true` to the body for a phone call instead of an SMS.

Verify with the code that arrives:

```sh
sig -X POST -H 'Content-Type: application/json' \
  http://signal-cli-rest-api:8080/v1/register/+46700000000/verify/123456
```

If the number has a registration PIN, send it as `{"pin":"..."}` in that
body.

Confirm it took — this lists the number once registration has worked, and is
an empty array before:

```sh
sig http://signal-cli-rest-api:8080/v1/accounts
```

Then add the bot to the Wordle group from your own phone, and find the group
id:

```sh
sig 'http://signal-cli-rest-api:8080/v1/groups/+46700000000'
```

Take **`internal_id`**, not `id`, into `SIGNAL_GROUP_ID`, and the number into
`SIGNAL_ACCOUNT`.

### Linking as a device on an existing account

The alternative: the bot rides along on a personal Signal account as a linked
device. It works, but it ties the bot to a personal number, and the link step
needs a QR code scanned within about a minute. It also makes answering
questions awkward: the bot answers when its account is mentioned, and on a
linked device that account is the operator's, so every mention of them in
the group is a question for the bot — and a reply to any of the operator's
own messages is read as a reply to a bot post, carrying their words along
as if the bot had written them. Turn replies off (`SIGNAL_REPLIES=false`)
on a linked device, or give the bot its own number.

```sh
sig 'http://signal-cli-rest-api:8080/v1/qrcodelink/raw?device_name=wordleland' \
  | qrencode -t ANSIUTF8i -m 2
```

Then scan it from Signal → Settings → Linked devices → Link new device.

**Use the inverted output — `ANSIUTF8i`, not `ANSIUTF8`.** On a dark
terminal the non-inverted form renders light modules on a dark ground, which
phone cameras generally refuse to read. `UTF8i` is the same thing without
colour codes if the terminal mangles those.

Note that the PNG endpoint cannot feed this: `qrencode` *generates* codes
from text and does not read images, so piping `/v1/qrcodelink` into it does
nothing useful. `/v1/qrcodelink/raw` returns the `sgnl://linkdevice?...` URI
as text, which is what `qrencode` wants. It needs signal-cli-rest-api 0.100
or newer; 0.94 returns 404.

If Signal calls the code invalid, the app read the QR and rejected its
**contents** — the URI had expired, or was truncated. Each request
invalidates the previous one, so re-run the pipeline and scan promptly rather
than adjusting how it is displayed.

## Editing players

A signed-in admin has `/admin/players`: the roster with each player's slug,
linked login, game count and membership, and an edit form behind each name
covering the display name, the slug, the linked login and whether they are
still in the group.

It writes through the same code the CLI does, so every change lands in the
activity log against the admin who made it. There is no delete — retirement is
clearing "still in the group", which keeps the history (§4). Everything else
in the CLI below is still CLI-only.

Changing a slug changes that player's URL, and the share link is a
capability URL people may have bookmarked. Renaming is cheap; re-slugging is
not free.

## The admin CLI

It is the same binary as the server and is invoked by absolute path,
because that image is distroless: no shell, so no `PATH` to resolve a bare
name against.

```sh
docker compose exec app /wordleland <noun> <verb> [flags]
```

`docker compose exec app bash` will not work, and neither will `ls` —
there is nothing in the image but the binary.

Every command that writes needs an acting admin, either `--as <address>`
before the noun or
`ADMIN_EMAIL` in the environment. The first user is the exception: nothing
exists yet that could authorise it.

Two commands need no database and no acting admin, so they answer even when
the schema has not been created or is the thing that is broken:

```sh
docker compose exec app /wordleland version
docker compose exec app /wordleland help
```

`questions list` is read-only too: the questions the Signal bot could not
answer over the last thirty days, newest first, for deciding what to teach
it next.

Lists print as a table. For a script, `--json` prints the values with their
types: times in UTC, `null` for what is absent, `[]` for an empty list. It
is a global flag, so it goes before the noun:

```sh
docker compose exec -T app /wordleland --json player list | jq -r '.[].slug'
docker compose exec -T app /wordleland --json identity pending | jq '.[].external_id'
```

It applies to every `list`, and to `identity pending`, `activity show`,
`slug show` and `diagnostics`. Any other command refuses it, before doing
anything. `activity list` still stops at its `--limit`, and only the table
says when there was more.

```sh
# An ingest token, for a curl client or another bridge. Shown once.
# The Signal bridge does not need one: it runs inside the app.
docker compose exec app /wordleland token create --label scripts

# The read-only share link.
docker compose exec app /wordleland slug show
docker compose exec app /wordleland slug rotate

# Players.
docker compose exec app /wordleland player add --name "Martin"
docker compose exec app /wordleland player list
docker compose exec app /wordleland player update --player martin --active=false

# Senders whose results are waiting, and claiming them.
docker compose exec app /wordleland identity pending
docker compose exec app /wordleland identity claim \
  --player martin --source signal --external-id <uuid> --dry-run

# Claimed identities, and fixing one mapped to the wrong player.
docker compose exec app /wordleland identity list
docker compose exec app /wordleland identity reassign \
  --source signal --external-id <uuid> --player other-player --move-results --dry-run

# Corrections. A hand-entered value wins over anything the Signal bridge sends.
# An admin can do the same in the browser: open the day's Puzzle page and
# press "Edit day" to add, correct or remove anybody's result for that day.
# A player whose login is linked to them can add or correct their own, from
# their row on the same page.
# --grid is optional: the guesses as rows of g, y and n — green, yellow,
# neither — joined by a slash, one row per guess.
docker compose exec app /wordleland results set --player martin --puzzle 1893 --guesses 4 --hard-mode
docker compose exec app /wordleland results set --player martin --puzzle 1893 --guesses 3 --grid nynny/ggnyn/ggggg
docker compose exec app /wordleland results unset --player martin --puzzle 1893

# Whether results are arriving and what the Signal bridge is doing: what
# Admin → Diagnostics shows, from a shell. Exits non-zero when no server
# answers or the bridge has stopped.
docker compose exec app /wordleland diagnostics

# The audit log the admin pages show, from a shell instead of a browser.
docker compose exec app /wordleland activity list
docker compose exec app /wordleland activity list --kind users --limit 20
docker compose exec app /wordleland activity show --id 42
```

The share link is a read-only capability: anyone who knows its URL can view
the board without signing in, but cannot change anything. Its path is visible
to the application and reverse proxy and may be retained in either service's
access logs or in a log aggregator. Treat access to those logs as
administrative access, and rotate the share slug if it is disclosed outside
that trusted boundary.

## Onboarding a player

The bridge does not know the roster, and identities are keyed on the
Signal account UUID rather than the display name, which anyone can change.
So a new player is claimed rather than guessed:

1. They post a result. It is held, and nothing reaches the board yet.
2. `identity pending` lists the sender with a display hint and how many
   results are waiting.
3. `identity claim` maps them to a player and replays everything held.

Until claimed, their results wait rather than being lost. Claiming with
`--dry-run` first shows what would be replayed.

If a sender was ever claimed to the wrong player, `identity reassign` repoints
the mapping. With `--move-results`, it also moves the results that specific
identity wrote — never a different identity's, and never anything entered by
hand — to the new player, skipping (and reporting) any puzzle the new player
already has a result for. Automated results that predate identity tracking
altogether are reported as untracked rather than guessed at; move any that
belong by hand with `results set`.

## Importing history

```sh
docker compose cp results.csv app:/tmp/results.csv
docker compose exec app /wordleland --as you@example.tld backfill \
  --file /tmp/results.csv --dry-run
```

The results file is `Date,Wordle` followed by one column per player. Cells
are `1`–`6`, `X`, either with a trailing `*` for hard mode, or empty for did
not play.

With no `--mapping`, each column header is read as a player slug and every
player is imported as active. A header that is not a slug is reported by
name, so the choice is to rename it or pass a mapping.

The mapping file is for the cases that need it: headers that are display
names rather than slugs, or a roster where somebody should be imported as
having left. It is `column_header,player_slug,active`, and supplying one
makes the two files agree in both directions — an unmapped column and a
mapping row matching no column both abort the run.

```sh
docker compose cp mapping.csv app:/tmp/mapping.csv
docker compose exec app /wordleland --as you@example.tld backfill \
  --file /tmp/results.csv --mapping /tmp/mapping.csv --dry-run
```

Backfill is an import rather than a sync: with a mapping it applies the
`active` column on every run, so re-running it after the roster has moved
on will resurrect anyone since retired.

## Running a staging instance

A staging instance has no Signal group to post to it, so its board is empty
until something fills it. `demo seed` and `demo tick` generate synthetic
players and history for exactly that; `demo clear` removes them again. All
three are gated on `DEMO_MODE=true` and refuse to run otherwise, and `serve`
logs a warning at boot whenever it finds the flag set — it must never be set
on the instance the group actually uses.

Give staging its own compose project name and its own `.env`, separate from
the real deployment's, so the two never share a volume:

```sh
docker compose -p wordleland-staging up -d
```

Its `.env` needs:

- `DEMO_MODE=true`
- its own `TOTP_KEY`, generated the same way as the real one and never
  reused across instances
- its own `APP_URL`, since emailed links are built from it
- `SIGNAL_ACCOUNT` and `SIGNAL_GROUP_ID` left unset, so no bridge starts

`signal-cli-rest-api` still starts alongside `app` — `compose.yml` does not
offer a way to leave it out — but with no account linked to it, it sits idle
and does nothing.

Keep `ADMIN_EMAIL` / `ADMIN_PASSWORD` set, the same as on a real deployment:
they only bootstrap the first administrator and are ignored once one exists,
so leaving them in place costs nothing and means a rebuilt staging instance
can always log back in. If `SMTP_*` is configured at all, point it at
something that will not deliver to a real address — a catch-all or a
disabled sender — since the synthetic roster is not a mailing list anyone
consented to join.

```sh
docker compose exec app /wordleland --as you@example.tld demo seed \
  --players 12 --days 200
```

`--seed <N>` makes a run reproducible; without it, seeding is left to vary.
Run it once against a fresh database. Running it again on top of an existing
seed is not a reset — it creates a second roster alongside the first, and
`player add`'s slug collisions are the only thing that would stop it. Use
`demo clear` first if the intent was to start over.

```sh
docker compose exec app /wordleland --as you@example.tld demo tick
```

Run this once a day, from cron on the host or an equivalent scheduler, to
keep the board moving after the initial seed. It is safe to run more than
once a day: a player who already has today's result is left alone rather
than replayed with a new one, and a retired player is never brought back.

```sh
docker compose exec app /wordleland --as you@example.tld demo clear --apply
```

Without `--apply` it only reports what it would delete. This removes every
player and their results, identities and held pending senders — everything
`demo seed` could have produced — but never the administrator account or
its 2FA enrolment, and never the activity log. It is a narrower operation than
resetting the deployment: `docker compose down -v` also drops the database
file itself, along with the admin account and the share link, so the next
boot bootstraps from `ADMIN_EMAIL` / `ADMIN_PASSWORD` again from nothing.
`demo clear` is for generating a new synthetic roster without redoing that
setup.

## Monitoring

`GET /healthz` on `:8080` is a **liveness** probe and only that. It answers
one question: would restarting help?

It fails when the database is unreachable, or when a configured Signal
bridge has stopped — the supervisor gives up after repeated panics, which is
a bug a restart genuinely clears.

It stays green when the bridge is merely disconnected and retrying. Bouncing
the app cannot reach signal-cli, and would only interrupt the backoff that is
already fixing it. Since the services merged, failing this probe takes the
board down too, so it is reserved for faults a restart addresses.

Everything else — when a result last arrived, how current the board is, what
is held for unclaimed senders, whether the bridge is connected, and which
build is running — is on **Admin → Diagnostics**. When something there
needs attention an admin is told from any page, by a badge on the avatar
and a list at the top of the account menu:
a bridge that has stopped or has been reconnecting for ten minutes, a board
with no result for a day and a half, and results held for a sender nobody
has claimed. The list also holds results players have entered or changed
for themselves, until the activity log has been opened. That page leads with freshness rather
than connection state on purpose: a bridge pointed at the wrong group is
connected, answering, and delivering nothing, and a connection indicator is
green throughout.

The version there is stamped into the binary at image build time, so it
describes the container you are actually looking at rather than the tag you
believe you deployed. A published image reports its release or the rolling
`main` tag, with the commit beside it; a locally built one reports `dev`,
since the build context excludes `.git` and has nothing to read a commit
from. `wordleland version` prints the same string without opening a browser.

`wordleland diagnostics` prints the same page for a shell. What it says of
the bridge it asks of the running server, over a Unix socket the server
keeps beside the database (`wordleland.sock`, readable only by the user the
app runs as) — so it works from `docker compose exec`, and says so when no
server is running rather than describing a bridge that is not there.

### A player's results stop arriving

When someone's posts are neither filed nor held as pending, they are not
reaching the app at all. The usual cause is a new phone: the bridge's account
never got that member's sender key for the group, so signal-cli cannot
decrypt anything they post there. `compose.yml` sets
`JSON_RPC_TRUST_NEW_IDENTITIES: always` so that a new phone's changed key is
accepted rather than refused, which is what usually loses the sender key;
without it, signal-cli waits for every changed key to be trusted by hand. The
app logs a warning for each message that still cannot be decrypted:

```
signal could not decrypt a message; ... sender=<uuid> type=ProtocolNoSessionException
```

`docker compose logs signal-cli-rest-api` shows the same failure as
`missing sender key state`. Things to try, quickest first:

1. Trust the member's new identity key (only needed without the setting
   above):
   ```sh
   sig -X PUT -H 'Content-Type: application/json' \
     -d '{"trust_all_known_keys": true}' \
     http://signal-cli-rest-api:8080/v1/identities/<bot number>/trust/<uuid>
   ```
2. Have them send the bot a direct message, then post in the group again.
3. Remove the bot from the group and add it back. A membership change makes
   every member's phone hand out fresh sender keys.

Nothing redelivers what could not be decrypted. Enter the missed days on
each day's Puzzle page ("Edit day", as an admin), or with
`wordleland results set`.

### Results posted while something was restarting are missing

Signal hands a message to a linked device once. Whether a message posted
while this stack was down survives depends on who was listening when
signal-cli fetched it.

`compose.yml` sets `JSON_RPC_RECEIVE_MODE: manual`, so signal-cli fetches
only while the app is attached to it: with signal-cli down, the app down, or
the app still reconnecting, messages wait on Signal's servers and arrive when
the app is back. A result for a puzzle more than a day old is still ignored
when it does, as a back-dated post is at any other time, and the log says so.
A question asked of the bot more than ten minutes before it arrives is not
answered: the conversation has moved on.

Without that setting — it needs signal-cli-rest-api 0.102, and an older
image ignores it — signal-cli fetches the moment it starts. The app
reconnects a few seconds later, so the whole backlog from an outage goes to
nobody. The two lines to compare are signal-cli's `Successfully connected to
signal-cli in daemon mode` and the app's `connected to signal`; whatever was
posted before the second one is the part to enter with `wordleland results
set`.

What remains is a message in hand when the app itself stops: signal-cli has
already told Signal it was delivered. That is a moment rather than an outage,
and the app drains what it holds before it exits.

## Development

```sh
go build ./...
go test ./...
```

The tests above need nothing installed. The browser suite drives a real
browser and checks what it makes of the pages — that following a link never
reloads the document, that a link to the same page keeps the scroll, that
the title does not move between views, that nothing sits at the foot of a
phone. They are behind a build tag, need a Chrome on `PATH`
(`WORDLELAND_CHROME` overrides), and run as their own CI job:

```sh
go test -tags browser -run TestBrowser ./internal/web/
```

Running the server directly, without Docker, needs the same environment
`compose.yml` would otherwise supply. Global flags (`--db`, `--as`,
`--json`) come before the noun — unlike a Docker `exec`, where they follow
`/wordleland` but still precede the noun the same way:

```sh
TOTP_KEY=$(head -c 32 /dev/urandom | base64) \
APP_URL=http://localhost:8080 \
ADMIN_EMAIL=you@example.tld \
ADMIN_PASSWORD=<12+ characters> \
  go run ./cmd/wordleland --db ./db.sqlite serve
```

`serve` takes `-port` if 8080 is taken — it belongs to the noun rather than
before it, the way `--db` does, and `APP_URL` has to name the same port:

```sh
... go run ./cmd/wordleland --db ./db.sqlite serve -port 8099
```

`APP_URL` matters here even though nothing sends mail: unset, cookies
default to `Secure`, and some browsers won't send a `Secure` cookie back
over plain `http://localhost`, which fails login with what looks like an
expired-session error rather than anything about cookies. Setting it to the
origin you're actually browsing from fixes that.

Two-factor is mandatory for the admin account, deliberately with no
bypass. Generate codes from a terminal instead of a phone, against the
secret the enrolment screen shows next to its QR code:

```sh
oathtool --totp -b '<SECRET_FROM_ENROLLMENT>'          # brew install oath-toolkit
python3 -c "import pyotp; print(pyotp.TOTP('<SECRET_FROM_ENROLLMENT>').now())"  # or, with pyotp installed
```

`compose.override.yml` adds build contexts and is picked up automatically,
so `docker compose build` works from a checkout and overrides the published
images with locally built ones.

### Exercising the demo verb locally

The `demo` verb works the same way against a local `go run` server as it
does in the Docker staging setup "Running a staging instance" describes
above — same subcommands, same `DEMO_MODE=true` gate — just with `--db`
and `--as` as global flags before the noun instead of following
`/wordleland`:

```sh
export DEMO_MODE=true
go run ./cmd/wordleland --db ./db.sqlite --as you@example.tld demo seed --players 10 --days 30
go run ./cmd/wordleland --db ./db.sqlite --as you@example.tld demo tick
go run ./cmd/wordleland --db ./db.sqlite --as you@example.tld demo clear --apply
```

`rm ./db.sqlite` between runs for a clean slate. Unset `DEMO_MODE` to
confirm the verb refuses to run without it — the same lockout "Running a
staging instance" relies on to keep it off a real deployment.

## Contributing

Branch naming, commit messages and how a pull request's history should
look are in [CONTRIBUTING.md](CONTRIBUTING.md).
