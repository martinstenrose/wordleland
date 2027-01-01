# The Signal bridge

Optional: without it the app runs normally and results are entered by hand.
The variables are in [configuration.md](configuration.md#signal-bridge). If
results stop arriving, see
[monitoring.md](monitoring.md#a-players-results-stop-arriving).

## Connecting Signal

Either register a number for the bot, which is recommended, or link it to an
existing account.

The commands below use this helper, because `signal-cli-rest-api` publishes no
ports:

```sh
sig() { docker run --rm --network wordleland_default curlimages/curl -s "$@"; }
```

### Registering a new number

The number must be able to receive one SMS or voice call.

1. Register it:

   ```sh
   sig -X POST -H 'Content-Type: application/json' \
     http://signal-cli-rest-api:8080/v1/register/+46700000000
   ```

2. If the answer is `Captcha required`, solve the one at
   <https://signalcaptchas.org/registration/generate.html>. The browser's
   developer console then shows `Prevented navigation to
   "signalcaptcha://{token}"`. Send the token without the `signalcaptcha://`
   prefix:

   ```sh
   sig -X POST -H 'Content-Type: application/json' \
     --data '{"captcha":"signal-hcaptcha-short.xxxx.registration.yyyy"}' \
     http://signal-cli-rest-api:8080/v1/register/+46700000000
   ```

   Add `"use_voice": true` for a phone call instead of an SMS.

3. Verify with the code that arrives. If the number has a registration PIN, add
   `--data '{"pin":"..."}'`:

   ```sh
   sig -X POST -H 'Content-Type: application/json' \
     http://signal-cli-rest-api:8080/v1/register/+46700000000/verify/123456
   ```

4. Check that the number is listed:

   ```sh
   sig http://signal-cli-rest-api:8080/v1/accounts
   ```

5. Add the bot to the Wordle group from your phone, then [find the group
   id](#finding-the-group-id).

### Linking to an existing account

This ties the bot to a personal number. **Set `SIGNAL_REPLIES=false`**:
otherwise every mention of you in the group is taken as a question for the bot.

```sh
sig 'http://signal-cli-rest-api:8080/v1/qrcodelink/raw?device_name=wordleland' \
  | qrencode -t ANSIUTF8i -m 2
```

Scan it within a minute, from Signal → Settings → Linked devices → Link new
device. If that fails:

- **The camera does not read it:** keep `ANSIUTF8i`, the inverted form, on a
  dark terminal. Use `UTF8i` if the terminal mangles colours.
- **Signal calls it invalid:** it has expired. Run the command again.
- **404:** signal-cli-rest-api is older than 0.100.

### Finding the group id

```sh
sig 'http://signal-cli-rest-api:8080/v1/groups/+46700000000'
```

Put **`internal_id`**, not `id`, in `SIGNAL_GROUP_ID`, and the number in
`SIGNAL_ACCOUNT`. Then run `docker compose up -d`.

## What it posts

| Post | Contents |
|---|---|
| Day | The best result, who posted first and last, notable events, and where the month stands. |
| Week (Monday to Sunday) | The winner, last place among those who played at least five days, the group's average against the week before, and up to three extras. |
| Month | The winner or winners, their average and the margin. |
| Year | Whoever won the most months, the best month anybody had, and how many players and results there were. A shared month counts for each of its winners. |

Each goes out when every active player has filed the last day's result, or just
after midnight. Retired players, and anyone who has not posted for seven days,
are not waited for. A day not played counts as an X in the week and the month.

- **After an outage** the daily and weekly recaps catch up by one day or week
  at most. The month's winner can still go out during the next month, and the
  year's during January. Nothing is posted twice.
- **The first time it runs**, nothing is posted about earlier days or weeks.
- **A month without results** gets no post, nor does a year with fewer than two
  months of them.

Posts use the players' display names. Turn each kind off with its
`SIGNAL_ANNOUNCE_*` variable; `SIGNAL_ANNOUNCE_MONTHS` covers the year too.

## Answering questions

Mention the bot in a message and ask, in your own words and language: "who's
leading this month?", "hur går det för Bo?", "what did I get on July 5?". It
can answer about:

- **Standings:** any month, week or span, one player or the whole table, and
  monthly wins.
- **The race:** who can still win the month, a tip on who will, and what a
  made-up result would change.
- **Players:** a profile, months, form, steadiness, and two players head to
  head.
- **Puzzles:** results on a day, and the hardest and easiest puzzles and
  weekdays.
- **Counts and records:** 2s, X's, the group's records, who usually posts first.
- **Words:** what a term in a post means and how scoring works.

One message can hold up to three questions. Follow-ups such as "och Bo då?"
work for ten minutes. Replying to one of the bot's posts and mentioning it asks
about that post, unless the app has restarted since.

"I" and "me" work once the sender has been
[claimed](administration.md#onboarding-a-player).

While it works on an answer, the bot reacts with 👀 and shows as typing. After
the first start the model takes a few minutes to download, and until then the
bot asks people to try again later.

### Privacy and accuracy

The model only works out what is being asked. The app supplies the figures and
the wording, so the bot can misread a question but not invent a score. The
model sees the question, the players' names, the asker's name, the date and any
bot post being replied to. It never sees results, contact details or accounts.

Questions the bot could not understand are kept for thirty days, without who
asked. Nothing else people write to it is stored. For follow-ups, the bot
remembers what the last question asked for, not its words, and only in memory.

### Testing it

```sh
# Questions it could not understand, newest first.
docker compose exec app /wordleland questions list

# Ask as a player would. Nothing is posted or kept.
docker compose exec app /wordleland ask --player Martin "vem är kvar att svara idag?"

# The same, as a follow-up to another question.
docker compose exec app /wordleland ask --player Martin --after "vem leder?" "och förra månaden?"

# Compare models on a fixed set of questions: accuracy, speed and prompt cache.
# Pulls missing models; never touches the database.
docker compose exec app /wordleland placing-test --model qwen3:4b,gemma4:e4b
```

If `placing-test` says the prompt cache does not work, every answer will take
tens of seconds on a CPU.
