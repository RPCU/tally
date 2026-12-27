# Tally

Shared bills: who pays what, when it comes up, and who has paid.

- A bill has a total, people, an amount for each (or an equal split, redone when
  people are added or removed), a schedule (once, or every few weeks, months or
  years) and a Discord channel.
- On the day, a message goes to the channel. It goes out again every day until
  everyone paid, and only tags the people who still have to. The last message
  follows what is paid on the page.
- **Remind now** sends the day's message at once. If nobody owes anything, it
  asks for the next date early. For admins and the bill's owners.
- People click **I paid** on the message, or on the page. Discord says who
  clicked, so nobody can answer for someone else.
- The bill's **owners** can mark others as paid and undo a payment. Nobody
  else can, admins included.

The page needs a sign-in (OpenID Connect). Admins manage people and bills;
the others only see the bills they are part of. People without an account can
still be on a bill and use the button.

One static Go binary, one JSON file for the data. Run a single replica.

## Settings

| Variable                   | Default            | Description                                                      |
| -------------------------- | ------------------ | ---------------------------------------------------------------- |
| `TALLY_PUBLIC_URL`         | required           | Address of the page, `https://…`. Sign-in returns to `/auth/callback`. |
| `TALLY_OIDC_ISSUER`        | required           | OpenID Connect provider.                                         |
| `TALLY_OIDC_CLIENT_ID`     | required           |                                                                  |
| `TALLY_OIDC_CLIENT_SECRET` | required           | Also encrypts the sessions: changing it signs everyone out.      |
| `TALLY_ADMIN_GROUP`        | required           | Value of the `groups` claim that makes an admin.                 |
| `TALLY_DISCORD_TOKEN`      |                    | The bot's token. Without it no message goes out.                 |
| `TALLY_TIMEZONE`           | `Europe/Paris`     | Time zone of the schedules.                                      |
| `TALLY_DATA_FILE`          | `/data/tally.json` |                                                                  |
| `TALLY_LISTEN_PORT`        | `8080`             |                                                                  |
| `TALLY_DEMO`               | `false`            | Made-up bills in memory, no sign-in, nothing sent.               |

## Discord bot

1. On <https://discord.com/developers/applications>, create an application.
2. Under **Bot**, reset the token and copy it to `TALLY_DISCORD_TOKEN`. It
   needs no privileged intent. Leave **Interactions Endpoint URL** empty: the
   bot connects to Discord itself, so the app needs no public address.
3. Open a bill on the page: it has a link that adds the bot to a server, then
   lists the channels.

## Development

```sh
devenv shell -- go run .   # demo data, http://127.0.0.1:8080
devenv shell -- go test ./...
```
