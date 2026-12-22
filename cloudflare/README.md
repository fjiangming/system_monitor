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
- A Cloudflare account with permission to deploy Workers and create R2 buckets.
- Git, Node.js/npm, and a running Docker daemon on the machine that performs the
  first deploy. Docker is only used to build the image; the deployed container
  has no Docker Socket.
- A created R2 bucket named `system-monitor-state`:

  ```sh
  npx wrangler r2 bucket create system-monitor-state
  ```

## Quick deploy

For a new account, this is the shortest supported path. Run it from a clean
checkout of the `cf` branch:

```sh
git clone --branch cf https://github.com/fjiangming/system_monitor.git
cd system_monitor/cloudflare
npm install -D wrangler
npx wrangler login
npx wrangler r2 bucket create system-monitor-state
npm run check
npx wrangler deploy
```

If the bucket already exists, the bucket-create command can be skipped. The
first deploy may take several minutes because Wrangler builds and uploads the
Go image. The deploy output prints the `workers.dev` URL.

## Step-by-step deployment

### 1. Prepare the account and checkout

Enable Workers Paid/Containers in the Cloudflare dashboard, then clone this
branch. Keep the repository checkout on the machine with Docker for every image
build. Do not create a public R2 bucket or expose a container port.

### 2. Install Wrangler and authenticate

```sh
npm install -D wrangler
npx wrangler login
```

The browser login must grant the account used for this project. Verify the
local configuration before deploying:

```sh
npm run check
npx wrangler deploy --dry-run --containers-rollout=none
```

### 3. Create the private state bucket

```sh
npx wrangler r2 bucket create system-monitor-state
```

The binding in `wrangler.toml` is private. Do not enable public access for this
bucket and do not change the `STATE_BUCKET` binding or bucket name after data
has been written without first exporting a backup.

### 4. Build and deploy the hub

```sh
npx wrangler deploy
```

The deployment creates one singleton Durable Object and one Container
application. The Worker does not expose an origin port; all traffic goes to the
Worker URL over HTTPS. Keep the command output and deployment version for
rollback notes.

### 5. Complete first-time setup

Open the printed `https://<name>.<account>.workers.dev` URL. The first
container startup prints a one-time initialization code to the Container
logs. Copy that code from the Worker/Container logs in the Cloudflare dashboard
and enter it on the setup page.

During setup:

1. Create an administrator with a password of at least 12 bytes.
2. Expand the reverse-proxy settings.
3. Set **Public URL** to the exact Worker URL, including `https://` and no
   trailing path.
4. Set **Trusted proxy** to `auto`.
5. Leave the listener at `0.0.0.0:18080`, TLS mode at reverse-proxy, and the
   data directory at its default. These values are fixed while the R2 bridge is
   enabled.

After saving, reload the page and confirm that login, cookie security, and
`https://<worker-url>/healthz` return successfully.

### 6. Enroll monitored hosts

In the hub, create a server under the server/probe settings and generate its
one-time Linux enrollment command. Run that command on the monitored Linux host
and start the probe service. Deploy and verify the hub before changing any
agents; this prevents a newer probe from sending data to an older hub.

### 7. Optional custom domain

After the `workers.dev` deployment works, attach a Worker Custom Domain in the
Cloudflare dashboard and repeat the **Public URL** setting with the custom
domain. Do not point a separate origin or proxy directly at port 18080.

## Persistence and data safety

Cloudflare Containers are not a persistent VM. Cloudflare may stop an inactive
instance, and its local filesystem can disappear when the instance is replaced.
This project compensates for that behavior as follows:

| Item | Behavior |
| --- | --- |
| Service availability | A singleton Durable Object starts the Container on demand. A five-minute alarm also starts it after a stop. The six-hour inactivity timeout prevents an idle instance from being treated as a permanent VM. |
| SQLite database | Every 60 seconds the hub makes a consistent `VACUUM INTO` snapshot and uploads it to the private R2 object for this Durable Object. |
| Encryption identity | `identity.key` is uploaded together with `monitor.db`; the pair is restored atomically on a fresh instance. |
| Restart recovery | A new instance downloads, validates, and restores the latest bundle before opening the database. Local state is never overwritten if a partial local installation already exists. |
| Failure window | A forced termination can lose writes since the last successful upload, normally at most about 60 seconds. Graceful shutdown also attempts one final upload, but platform termination is not guaranteed to be graceful. |
| Size limit | The compressed state bundle is limited to 90 MiB. Reduce retention before deploying if the database is close to that size. |

R2 is the persistence layer, not an in-process database replica. Keep a second
copy using the application's manual backup flow and test restoring it before
changing retention or deleting the bucket. If R2 uploads repeatedly fail, the
hub logs the error but cannot make the ephemeral filesystem durable by itself.

## Updating and recovery

Deploy the hub image before updating agents:

```sh
git pull --ff-only origin cf
npm install -D wrangler
npm run check
npx wrangler deploy
```

The next request or Durable Object alarm starts the new Container. R2 restores
the latest verified state bundle. If a deployment is unhealthy, roll back to a
previous Worker version in the Cloudflare dashboard before changing agents.

If the R2 object is missing, the hub starts as a fresh installation and shows a
new setup code; it does not silently invent the previous users or probe
identities. Restore the application's manual backup rather than deleting the
bucket. If the state bundle is too large, lower the data retention settings in
the hub and wait for the next successful upload before redeploying.

The Worker overwrites client forwarding headers and sends the public host and
HTTPS scheme to the container; `auto` trusts only the private peer that reaches
the container. Do not add Cloudflare's public address ranges as trusted
proxies.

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
