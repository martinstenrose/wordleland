# Monitoring and troubleshooting

**Admin → Diagnostics** shows when a result last arrived, what is held for
unclaimed senders, the state of the bridge, and the running version. Admins get
a badge on their avatar when something needs attention. From a shell:

```sh
docker compose exec app /wordleland diagnostics   # non-zero exit if the server or bridge is down
docker compose exec app /wordleland version
```

Look at when the last result arrived, not only at the connection: a bridge set
to the wrong group is connected but receives nothing.

`GET /healthz` on `:8080` fails only when a restart would help: the database is
unreachable, or the bridge has stopped. It stays green while the bridge is
reconnecting.

## A player's results stop arriving

If their posts are neither filed nor pending, the app cannot read them. The
usual cause is a new phone. The log then shows:

```
signal could not decrypt a message; ... sender=<uuid> type=ProtocolNoSessionException
```

and `docker compose logs signal-cli-rest-api` shows `missing sender key state`.
Try, in order:

1. If `compose.yml` does not set `JSON_RPC_TRUST_NEW_IDENTITIES: always`, trust
   the member's new key (`sig` is defined in
   [signal.md](signal.md#connecting-signal)):
   ```sh
   sig -X PUT -H 'Content-Type: application/json' \
     -d '{"trust_all_known_keys": true}' \
     http://signal-cli-rest-api:8080/v1/identities/<bot number>/trust/<uuid>
   ```
2. Have them send the bot a direct message, then post in the group again.
3. Remove the bot from the group and add it back.

Missed results are not delivered again.
[Enter them by hand](administration.md#in-the-browser).

## Results posted while something was restarting are missing

Messages posted during an outage normally arrive when the app is back. They
are lost if `compose.yml` does not set `JSON_RPC_RECEIVE_MODE: manual`, or if
signal-cli-rest-api is older than 0.102, which ignores it. Rarely, a message
being handled at the moment the app stops is lost too.

Some are skipped on purpose: results for a puzzle more than a day old, which
the log mentions, and questions to the bot older than ten minutes.

[Enter missing results by hand](administration.md#in-the-browser).
