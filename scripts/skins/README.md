# Per-instance skins

One directory per deploy target, named after the host/guest you pass to
`scripts/deploy.sh` (`code-mesh`, `code-public`, ...). Whatever is in here is
copied to that instance's `/var/lib/soft-serve/skin/` on deploy. The instance's
`config.yaml` then points at the files:

```yaml
skin:
  title: "Middlefork Code"
  logo: "skin/logo.svg"
  favicon: "skin/favicon.png"
```

See the "Skinning" section in `SPRINKLES.md` for the colors.

Tenants (`tenants:` in config.yaml) get a subdirectory each, so instance and
tenant files do not collide: `code-public/natorinator/logo.svg` is referenced as
`skin/natorinator/logo.svg` from that tenant's `skin:` block. See `tenant-site.md`.
