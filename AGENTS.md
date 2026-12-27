# AGENTS.md

- Go, standard library plus `discordgo` (the bot's websocket). No build step
  for the page: plain CSS and one JavaScript module in `web/static`, embedded.
- `internal/bill` has all the rules (schedule, rounds, who may do what, daily
  reminders) and the JSON file. `internal/discord` is the bot, `internal/auth`
  the sign-in, `internal/server` the API, `internal/demo` made-up data.

## Check

```sh
devenv shell -- bash -c 'gofumpt -l . && go vet ./... && go test -race ./...'
```

## Rules

- A round copies the shares when it opens. What was paid never changes when
  the bill is edited.
- Only a bill's owners can mark others as paid or undo it. Being an admin is
  not enough. Everyone can say they paid their own share, on the page (linked
  account) or on Discord (the clicker's ID, from Discord).
- Reminders tag only people who still have to pay: `allowed_mentions` lists
  them and `parse` stays empty, so no name or note can tag anyone else.
- A change to who has to pay goes through `changeRound`: the last reminder on
  Discord is edited to match, without tagging anyone.
- People who aren't admins only get the bills they are part of. New routes go
  through `private` or `admin`, and in `TestSignInRequired`.
- One replica: the data is one file, and two bots would remind twice. During an
  update the new process waits for the old one (`bill.Lock`).
- Never log the bot's token or an interaction's address (`discord.safe`).
  OpenChoreo alerts on any `ERROR` log line: use Warn unless the app stops.
- The CSP allows no inline script or style. Names go through `textContent`.
- The palette is the RPCU homepage's (`theme` in atlas'
  `clusters/production/glance/glance.yml`). Check dark, light and mobile.
- `workload.yaml` has no `visibility: external` on purpose, it would publish a
  public address. Its port must match `TALLY_LISTEN_PORT`.
- Pushing to `main` builds `zot.rpcu.io/public/tally:<8-char SHA>`. Promotion
  to `public`, the production cluster, is manual. See hestia.
