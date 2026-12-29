# Secret Santa 🎅

A small, over-the-top kitschy Secret Santa web app for one phone passed around the table.
Blinking Christmas lights, falling snow, Santa flying by, and the draw itself without paper slips in a hat.

## What it does

1. **Make a group** and type the names of everyone who takes part.
2. **Say who may not draw whom**: couples, brothers and sisters. An exclusion works both ways.
3. **Draw.** Nobody draws themselves or someone they are excluded with. Where possible, two people never
   draw each other (A → B and B → A). If the exclusions make a draw impossible, the app says so.
4. **Pass the phone.** The screen says *"Geef de telefoon aan Anna"* (give the phone to Anna). Anna taps
   **"Ho ho ho, but for whom?"**, sees her name, and taps **"Next Santa"**, which hides it again and asks for the
   next person. Someone not there yet can be skipped and comes back later. Forgot your name? There is a
   *show again* option at the end, behind an "are you really …?" check.

Nobody, not even the organiser, ever sees the full list in the app.

### Not together? Personal links

After the draw, **🔗 Persoonlijke links** gives one link per name (`/r/<random 128-bit token>`). Send everyone
their own link, for example on WhatsApp. The link shows only who that person drew.

- The page behind a link is always the same and holds no name, not even in its title or preview tags. The match
  is only fetched when the person taps the button (a POST). Link previews only GET the page and run no
  JavaScript, so a WhatsApp preview never shows a name and does not count as opening the link.
- The first time a link is opened is recorded. Opening it again still works, but warns that it was opened
  before and when, so a forwarded or peeked link shows up. The organiser sees per name whether the link was
  opened, never who drew whom.
- A new draw or a changed list makes all old links stop working.

The interface is in Dutch; the buttons are in kitschy English.

## How it works

- One Go binary, standard library only, with the web page (vanilla JavaScript, no frameworks, no CDN) embedded.
- State is one JSON file, `groups.json`, in the data directory (written atomically).
- No accounts: a group lives at `/g/<id>`, a random 128-bit id. Whoever has the link can edit the group and
  run the reveal, so share the link only with the organisers. Groups you made are remembered in your browser.
- Limits for a public site: 60 names per group, 1000 groups, 60 new groups per hour, and a group is deleted
  180 days after its last change.
- Strict Content-Security-Policy and other security headers; writes from other sites are refused.

## Hosting

You need Docker and a reverse proxy that does TLS (Caddy, nginx, Traefik, a NAS's built-in proxy, ...).

```sh
git clone https://github.com/h3xh0und/secret-santa.git
cd secret-santa
mkdir data && sudo chown 65532:65532 data     # the container runs as uid 65532
docker compose up -d --build
```

The app now listens on `127.0.0.1:8080`. Point your proxy at it, for example with Caddy:

```
santa.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

Make plain HTTP redirect to HTTPS and send HSTS from the proxy. If your proxy cannot send HSTS, set
`SANTA_HSTS=1` and the app sends it itself.

The image builds from source, runs `go vet` and the tests, and ends up as a static binary in an empty
(`scratch`) image with a health check.

### Options

| Flag | Environment | Default | |
|---|---|---|---|
| `-addr` | | `:8080` | listen address |
| `-data` | | `/data` | data directory with `groups.json` |
| `-hsts` | `SANTA_HSTS=1` | off | send `Strict-Transport-Security` |
| | `SANTA_TRUSTED_PROXY` | none | reverse proxies (addresses or CIDRs, comma separated) whose `X-Forwarded-For` is believed for the client address in the logs |
| | `OTEL_EXPORTER_OTLP_ENDPOINT` | none | send OpenTelemetry traces over OTLP/HTTP (with the usual `OTEL_*` variables) |

### Logs

One JSON object per line on stdout, with [ECS](https://www.elastic.co/guide/en/ecs/current/) field names
(`@timestamp`, `log.level`, `message`, `trace.id`). Every group action is an audit line (`labels.audit: "true"`,
`event.action` such as `group-create`, `group-draw`, `link-reveal`, `event.outcome`, `source.ip`). Names never go
into the log; a group appears only as a short one-way hash of its id, because the id itself is the key to it.

### Your own background

Put a picture at `data/background.jpg` (a still from your favourite Christmas film works great) and it
becomes the backdrop. Without one, the page uses a dark green glow. No picture ships with the repository.

### Without Docker

```sh
go build -o santa .
./santa -addr 127.0.0.1:8080 -data ./data
```

### Backup

Copy `data/groups.json`.

## Development

```sh
go test ./...
go run . -addr :8080 -data /tmp/santa
```

## Licence

MIT, see [LICENSE](LICENSE). The fonts are under the SIL Open Font License, see
[web/fonts/README.md](web/fonts/README.md).
