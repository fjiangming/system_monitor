# Cloudflare deployment

This directory deploys the existing Go hub as a Cloudflare Container managed by
a single Durable Object using the `durable_object` scheduling policy. Linux
agents continue to run on the monitored hosts and connect to the Worker URL over
HTTPS. The hub container never receives a Docker Socket and never executes host
commands.

The container image has an opt-in state bridge. On a fresh Container instance,
the hub restores `monitor.db` and `identity.key` from the private R2 object; it
uploads a verified gzip bundle every 60 seconds and once during graceful stop.
The bridge is bounded to 90 MiB, so reduce retention before deployment if the
database is larger. A forced platform termination can still lose changes made
since the last upload. This is a compatibility deployment, not a replacement
for an external backup.

## Prerequisites

- Cloudflare Workers Paid with Containers enabled.
- A created R2 bucket named `system-monitor-state`:

  ```sh
  npx wrangler r2 bucket create system-monitor-state
  ```

- Docker running locally for the first `wrangler deploy` because Wrangler
  builds the image from the repository Dockerfile.

## Deploy

Run these commands from this directory:

```sh
npm install -D wrangler
npx wrangler login
npx wrangler deploy
```

The generated `workers.dev` URL is the hub URL to enter when enrolling agents.
For a custom domain, attach a Worker Custom Domain in Cloudflare after the
first successful deployment. Do not expose a separate origin port.

On first initialization, leave the service in reverse-proxy mode, set the
public URL to the exact Worker/custom-domain URL, and use `auto` for trusted
proxies. The Worker overwrites client forwarding headers and sends the public
host and HTTPS scheme to the container; `auto` trusts only the private peer
that reaches the container. Do not add Cloudflare's public address ranges as
trusted proxies.

## Updating and recovery

Deploy the hub image before updating agents. `wrangler deploy` rolls out the
single Container; the next request or Durable Object alarm starts it again if
Cloudflare has stopped it. R2 holds the latest verified state bundle for that
Durable Object. Keep a second copy using the application's normal manual
backup flow before changing retention or deleting the R2 bucket.

Cloudflare Containers are not a general persistent VM. The runtime can stop an
inactive instance and the local filesystem is ephemeral, so the R2 bridge must
remain enabled. The current program's local data-directory migration is not
useful in this mode; keep the default `/var/lib/system-monitor/data` path,
`0.0.0.0:18080` listener, and reverse-proxy TLS mode. The hub rejects changes
to those three values while the Cloudflare state bridge is enabled because the
Worker and R2 restore path depend on them.

## Local checks

```sh
npm run check
```

Deploying requires a Cloudflare account and Docker; it is intentionally not
run by the repository test suite.
