# Deploy manifests

Four: Render's, Fly's, Coolify's and Compute Engine's (#13, #177). Vercel,
Netlify and Cloud Run are out on purpose: stateless and scale-to-zero kills
the indexer.

- `render.yaml` (root) is the one with a button. **A Blueprint cannot ask
  for an optional setting**, so it names `PORT` and the two credentials and
  nothing else; a value in the file is re-imposed on every sync.
- The root `fly.toml` is for `fly launch --from <repo> --copy-config`. The
  demo's is `deploy/demo/fly.toml`, deployed with `--config` by
  `scripts/demo-reset.sh`. Never merged.
- `deploy/coolify/compose.yaml` runs the published image on a named volume;
  the root `compose.yaml` builds for development.
- `deploy/gce/cloud-init.yaml`: Container-Optimized OS on the free e2-micro,
  the image and Caddy as systemd units, credentials in instance metadata.
  The catch is 1 GB of egress a month, and `gce.md` leads with it.
- **Pages live in `doc/deploy/`**: one per platform, and `s3.md` and
  `database.md` per seam.
- **On any new platform, check who owns the mount.** The image runs as 65532
  and carries an empty `/data` owned by it, so Docker's fresh named volume
  works (#177). Railway's volumes are root-owned whatever the image says.
- SFTP on Fly is a TCP service of its own that a shared IPv4 does not carry
  (#643).
