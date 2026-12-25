# Running Soft Serve with Sprinkles in Docker

There is no published image for this fork yet. Charm's images
(`charmcli/soft-serve`, `ghcr.io/charmbracelet/soft-serve`) are upstream Soft
Serve: no web UI, and no fixes after v0.12.4. Build an image from this
repository instead; the `Dockerfile` wraps a binary you build first:

```sh
make web                                           # the embedded web UI
CGO_ENABLED=0 go build -trimpath -o soft ./cmd/soft
docker build -t soft-serve-with-sprinkles .
```

Here’s how you might run `soft-serve` as a container.  Keep in mind that
repositories are stored in the `/soft-serve` directory, so you’ll likely want
to mount that directory as a volume in order keep your repositories backed up.

```sh
docker run \
  --name=soft-serve \
  --volume /path/to/data:/soft-serve \
  --publish 23231:23231 \
  --publish 23232:23232 \
  --publish 23233:23233 \
  --publish 9418:9418 \
  -e SOFT_SERVE_INITIAL_ADMIN_KEYS="YOUR_ADMIN_KEY_HERE" \
  --restart unless-stopped \
  soft-serve-with-sprinkles
```

Or by using docker-compose:

```yaml
---
version: "3.1"
services:
  soft-serve:
    image: soft-serve-with-sprinkles
    container_name: soft-serve
    volumes:
      - /path/to/data:/soft-serve
    ports:
      - 23231:23231
      - 23232:23232
      - 23233:23233
      - 9418:9418
    environment:
      SOFT_SERVE_INITIAL_ADMIN_KEYS: "YOUR_ADMIN_KEY_HERE"
    restart: unless-stopped
```

## Skinning an instance

Each container can wear its own logo, wordmark, and colors. Put the image files
in the mounted data directory and point the `skin:` block of its `config.yaml`
at them (paths are relative to `/soft-serve` and must stay inside it):

```yaml
skin:
  title: "Middlefork Code"
  logo: "skin/logo.svg"
  light: { accent: "#2563eb" }
  dark: { accent: "#60a5fa" }
```

Or pass the same settings as environment variables, which is handy when several
containers share one image:

```yaml
    environment:
      SOFT_SERVE_SKIN_TITLE: "Middlefork Code"
      SOFT_SERVE_SKIN_LOGO: "skin/logo.svg"
      SOFT_SERVE_SKIN_LIGHT_ACCENT: "#2563eb"
      SOFT_SERVE_SKIN_DARK_ACCENT: "#60a5fa"
```

The full key list is in SPRINKLES.md under "Skinning".

One container can also serve several white-labeled hostnames, each with its
own skin and scoped to a repository-name prefix, through a `tenants:` list in
`config.yaml` (YAML only); a tenant can also show a landing page kept as a
Markdown file in one of its repos. See SPRINKLES.md under "Tenants
(white-label lite)".

> **Warning**
>
> Make sure to run the image without a TTY, i.e.: do not use the `--tty`/`-t`
> flags.
