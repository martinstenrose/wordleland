# Wordleland repository instructions

These shared instructions apply to all coding agents and human contributors
working in this repository.

Self-hosted Wordle tracker for a group of friends. Results arrive
automatically from a Signal group; manual entry and admin correction also
supported.

**Stack:** Go · SQLite (`modernc.org/sqlite`, pure Go) · `net/http` ·
`html/template`, server-rendered · Docker.

Standard library first. A dependency needs a reason — the point of this stack
is a small footprint and a small attack surface. No npm, no SPA framework, no
client-side rendering by default. Charts are server-generated SVG.

The JavaScript this app ships is three files under `internal/web/static/`:
`htmx.min.js`, vendored, which does the fetching and swapping the
enhancements need, declared as attributes in the templates; `sse.min.js`,
its server-sent-events extension, vendored the same way, for the pages
that redraw when a result lands; and `app.js`, which carries what htmx
cannot express. A vendored file is upgraded by copying a newer one in;
there is no other step. The rule for what belongs in
`app.js` is a narrow one, decided deliberately rather than left to whether
a given feature "adds value": **JS is for what cannot exist without it** —
a keyboard shortcut, an overlay with no page behind it — not for making an
already-working feature nicer. Concretely:

- Everything JS adds must degrade to a working, server-rendered path. A
  feature is the server-rendered route first; script only adds a shortcut
  or an inline affordance on top of it. The search box (`GET /search`,
  `internal/web/search.go`) is the model: the route works with zero
  script, and the `⌘K` overlay is `app.js` fetching that same route's
  markup, not a second implementation of search.
- No build step, no npm. htmx is a file copied into `static/` and
  embedded like the stylesheet — its version and why it was taken are in
  `docs/decisions.md` — and upgrading it is copying a newer file. Needing
  more than that is a sign to have this conversation again, not a reason
  to reach for a bundler or a framework quietly.
- New client behaviour gets a header comment stating what it does and
  what still works with it absent, disabled, or failing to load — the
  convention `app.js`'s existing popup-positioning code already follows.
- Where a Go test can pin the server-rendered fallback, it does. Where the
  behaviour is only visible in a browser — whether a press reloaded the
  document, where the page is scrolled to, where focus went, whether two
  headings are the same height — `internal/web/browser_test.go` pins it:
  behind a build tag (`go test -tags browser ./internal/web/`), driving
  the Chrome on PATH, run as its own CI job. A JS-only behaviour neither
  can reach is a gap to state, not to paper over with a test that doesn't
  actually exercise a browser.

This was an open question for a while — do not read an old comment or PR
elsewhere as having settled it any other way than what's written here.

**Layout:** one Go module, one binary.

- `cmd/wordleland` — `serve` runs the server and, when Signal is configured,
  the bridge. The same binary carries the admin verbs (users, players,
  corrections, backfill).
- `internal/web` · `internal/store` · `internal/ingest` · `internal/bridge` ·
  `internal/wordle` · `internal/stats` · `internal/auth` · `internal/config` ·
  `internal/announce` · `internal/reply` · `internal/picture`

`internal/ingest` holds the rules for filing a result, because the HTTP
endpoint and the Signal bridge both need them and a second copy would drift.

Three compose services: `app`, `signal-cli-rest-api` (bbernhard image,
off-the-shelf) and `ollama` (off-the-shelf, the language model that reads
questions asked of the bot — it only ever turns a question into a request;
every figure in an answer comes from `internal/stats`). Self-hosted with
Docker Compose: no platform-as-a-service, no managed database, and nothing
in the deploy that needs more than Docker and an `.env` file.

Auth is hand-rolled (argon2id, server-side sessions, TOTP via `pquerna/otp`).
This is deliberate; do not introduce an auth framework. The details that are
ours to get right — enrolment order, secret encryption, replay protection,
rate limiting, the two-step login — are commented where they happen.

## Sources of truth

- **The code is authoritative on what.** The schema, the routes and the CLI
  describe themselves, and the comments carry the local reasons. There is no
  separate specification to keep in step, deliberately — there was one, and
  it drifted.
- `docs/decisions.md` holds what the code cannot: findings from data that is
  not in this repository, arguments that span several packages, and the
  things deliberately not built. Read it before changing how scores are
  counted, how identities resolve, or anything in auth.
- `README.md` and the guides it links to in `docs/` are for whoever runs
  this, the owner included: what it does, how to run it, what every variable
  means, and what goes wrong. Written for a stranger, because the owner is
  one too a year later. The README stays short — what this is, a quick start
  and an index — and the detail goes in the guide for its topic:
  `configuration.md`, `deployment.md`, `signal.md`, `administration.md`,
  `monitoring.md` or `development.md`. Read the relevant one before touching
  configuration, the deploy, or a CLI verb: a change there that leaves it
  stale is the same mistake as leaving `docs/decisions.md` stale.
- This file is for whoever works on the code, human or agent: how the
  project is built, why it is built that way, and the standing constraints.
- Neither is a place for who the owner is or what else they run. A rule that
  reads as being about one person belongs in neither.

## Personal data

Never commit personal data about anyone other than the repo owner. That
includes real names, Signal display names, account UUIDs, phone numbers,
email addresses, and real scores belonging to identifiable people. Use
"Martin" or synthetic names in examples, docs, fixtures and test data.

**Nor does the repository describe where or how any particular copy of it is
run.** No hostnames, no domains, no orchestration or hosting products, no
network layout. That is somebody's private infrastructure, and it is of no
use to a reader anyway: what belongs here is the *constraint* a decision was
made against — self-hosted, no managed database, mail optional. "A
deployment with no mail server is supported" is the useful half; naming the
machine is the half that should not be public.

## Starting a task

**Start from a fresh `origin/main` unless told otherwise.** Before reading
code or making a change, `git fetch origin` and branch from `origin/main`
(`git switch -c <branch> origin/main`, or a worktree based on it) — not
from whatever branch or stale `main` the checkout happens to be on. Code
read from an old HEAD answers the question about a repository that no
longer exists, and a branch cut from one carries someone else's unmerged
work into the pull request. If the task names a branch or a pull request
to continue, fetch and use that instead, rebased onto `origin/main` only
if asked.

## Contributing

Branch naming, commit messages, "every commit builds on its own" and how
a pull request's history should look are in @CONTRIBUTING.md, for every
contributor; what follows adds to it.

Every commit written with an agent includes a final `Co-Authored-By` trailer
naming the model that did the work, using its provider's noreply address.
Follow the style already established in the history:

```
Co-Authored-By: Claude Sonnet 5 <noreply@anthropic.com>
Co-Authored-By: Claude Opus 4.8 <noreply@anthropic.com>
Co-Authored-By: Codex GPT-5.6 Sol <noreply@openai.com>
```

Use the identity and full model version of the agent that actually wrote the
commit, including the minor version when it has one. Do not omit the trailer,
replace it with prose in the pull request, or copy an example's identity when
a different model did the work.

**Fold a fix into the commit it fixes before a pull request is ready, not
at merge.** CONTRIBUTING.md says the history `main` gets is the story of the
change, not of reaching it. The repository allows no squash merge, so the
commits a pull request has when it is merged are exactly what `main` gets.
Several commits are fine when each is its own change — a feature, a fix,
a refactor — and builds on its own. What must not reach `main` is a commit
that fixes, corrects, reworks or reverts something introduced earlier in
the same pull request: fold it into the commit it fixes with `git commit
--fixup=<sha>`, then `GIT_SEQUENCE_EDITOR=true git rebase -i --autosquash
origin/main` and `git push --force-with-lease`. Do it before the pull
request is marked ready (open it as a draft until then) and again after
every review round that adds such a fix. In a stack of pull requests, fold
each branch's fixes and rebase the branches above it onto the result. Only
rewrite a branch you created. An agent that cannot force-push says so and
leaves the pull request in draft; it does not mark it ready or merge it
with the fixes still separate.

## Before a change is done

**A fix gets a test that fails without it.** Then check that it does: remove
the fix, watch the test go red, put it back. A test written from the fixed
code often passes either way, which is worse than no test — it makes the
next person confident about something nobody checked. The same goes for a
guard against a case that cannot currently happen: if the assertion can
never fire, it is decoration.

**Say what was not verified.** A summary that lists checks implies they all
ran. If something was skipped, could not be exercised here, or was only
covered indirectly, say so in that many words.

**Documentation follows behaviour, but only where it is not already
written.**

- `docs/decisions.md` — when the *reason* changes and the code cannot carry
  it: a scoring rule, how identities resolve, anything in auth, and anything
  a reader would otherwise have to reverse-engineer from data not in this
  repository. Also when something moves out of "Known problems", so the
  file does not keep warning about a thing that is fixed.
- The guides in `docs/` — when running or operating it changes: a variable,
  a volume, a command, a workflow. `README.md` only when the quick start or
  the index does.
- A comment, when the reason is local to the code it explains.

Do not restate what the code already says. A comment or a doc line that
repeats the signature above it is a line that will go stale and mislead.

**One name per thing.** The same concept under two names in the code, the UI
and the schema is how "dashboard", "board" and "leaderboard" ended up
meaning one page. If a rename is right, finish it — comments, test names,
user-facing copy and commit scopes included — rather than leaving the old
word in the places nothing compiles against.

**Checks before every push, however small the change:** `gofmt -l ./cmd
./internal`, `go vet ./...`, `staticcheck ./...`, `go test ./...`. The
tests take seconds, so a push is never the first place they run. `go test
-race ./...` takes minutes and has its own CI job; run it locally when a
change touches goroutines or shared state. A change to `app.js`, `app.css`
or a template also means `go test -tags browser -run TestBrowser
./internal/web/`, with a Chrome on PATH; CI runs it regardless. CI also
runs `govulncheck` and CodeQL, weekly as well as per pull request. A deliberate lint exception
carries a `//lint:ignore` naming the reason.

**Keep the suite fast.** A top-level test starts with `t.Parallel()`,
unless it changes process-wide state — assigns `time.Local`, sets the
environment — and then it stays serial. A test helper that starts something
closes it in `t.Cleanup`. Tests outside `internal/auth` hash passwords with
`authtest.HashPassword`, argon2 at its minimum cost: the web tests through
the server's `hashPassword` seam, the CLI's through its `hashPassword`
variable. Code that hashes goes through one of those, never
`auth.HashPassword` directly, so the tests can swap it.

The `go` directive in `go.mod` is a **floor**, and CI installs exactly it.
Dependabot does not raise the patch version, so it would go stale silently
and take the whole standard library's advisories with it.
`.github/workflows/go-patch.yml` opens a pull request for each new patch
release of the same minor instead; `govulncheck` catches what slips past it.
