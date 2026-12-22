# Maintenance Ledger

## 2026-12-22: Cloudflare Container compatibility on `cf`

The user requested a Cloudflare-compatible deployment on the dedicated `cf`
branch. This is a source/configuration change only; no Cloudflare account,
production deployment, agent enrollment, or server connection was performed.

- `cloud_state.go`, `cloud_state_test.go`, `main.go`: add an opt-in state bridge
  for ephemeral Container disks. A fresh hub restores a bounded, validated gzip
  bundle containing `monitor.db` and the paired `identity.key`; the running hub
  periodically uploads a SQLite `VACUUM INTO` snapshot and flushes once during
  graceful shutdown. The bridge is disabled unless
  `SYSTEM_MONITOR_CLOUD_STATE` is present, keeps normal self-hosted behavior
  unchanged, refuses to overwrite local state, rejects unsafe archive members,
  limits bundles to 90 MiB by default, and fixes the Cloudflare listener,
  reverse-proxy mode, and data directory so a fresh instance restores the same
  state.
- `Dockerfile`: accept the Cloudflare state endpoint as a build-time image
  variable, without changing ordinary images when it is empty.
- `cloudflare/src/index.js`, `cloudflare/wrangler.toml`, `cloudflare/package.json`,
  `cloudflare/README.md`: add a singleton Durable Object Container wrapper on
  port 18080, a private R2 gateway scoped to that Durable Object, readiness and
  restart alarms, a six-hour inactivity timeout, and deployment/recovery
  instructions. The wrapper contains no Docker Socket or command execution
  capability. The state gateway requires an explicit bounded Content-Length on
  uploads so the documented R2 bundle limit also applies to malformed requests.
  The Container uses Cloudflare's current `durable_object` scheduling policy;
  the image and `basic` instance are selected explicitly at startup.
  `cloudflare/README.md` now includes quick-deploy and full step-by-step
  operator instructions, first-setup steps, agent enrollment order, update and
  rollback flow, and an explicit persistence/data-loss analysis. It is now
  written in Chinese and includes a detailed attack-surface/risk analysis,
  including account, Worker, R2, credential, probe-host, egress, and usage-cost
  risks, including the requirement to account for probe API bypass/service
  tokens when putting Cloudflare Access in front of the Worker. It also explains
  sample freshness, exact versus estimated traffic, counter gaps, retention,
  and the limits of CPU, memory, disk, Docker, and HTTP-check readings.
- `auth.go`, `api.go`: preserve the public host and scheme through the Worker
  forwarding headers only when the peer is already a trusted proxy, so secure
  cookies and same-origin checks continue to work on a `workers.dev` or custom
  domain without accepting client-supplied forwarding headers.
- `package.json`, `README.md`: include the Worker syntax check and document the
  Cloudflare deployment limitations, R2 recovery behavior, 90 MiB bound, and
  agent-first rollout order.

Verification for this change: `go test ./...`, `node --check cloudflare/src/index.js`,
`node --check web/app.js`, and `git diff --check` pass locally. Actual
`wrangler deploy` remains an operator action requiring a Cloudflare account and
Docker; it was not run here. Wrangler 4.176.2
`deploy --dry-run --containers-rollout=none` parses the Worker, R2 binding, and
Durable Object Container configuration successfully without credentials.

## 2026-11-21: Initial independent system monitor

Authorized scope: implement the approved responsive monitoring interface, manage
runtime settings in the browser, collect Linux and Docker status with a separate
agent, perform authenticated and audited container restarts, test the complete
service, and publish the source to fjiangming/system_monitor. No production
deployment or business application changes are authorized.

The initial implementation comprises the Go hub and agent, embedded web assets,
SQLite persistence and migrations, authentication and encrypted secrets, typed
configuration, monitoring and notification workers, installation/build assets,
documentation, and focused unit, integration, Docker, and browser tests. Detailed
verification and file inventory follow.

### File inventory and behavior

| Files | Initial implementation |
| --- | --- |
| `main.go`, `filelock_linux.go`, `filelock_windows.go` | Hub/agent command entry, single-instance locking, bounded runtime logs, live listener/TLS application with rollback, consistent data-directory migration and internal relocation records. |
| `model.go`, `store.go` | Validated web-managed settings, SQLite schema, encrypted credentials and key verification, CAS updates, one-use enrollment, durable immutable-target jobs, deduplication, retention/capacity bounds, atomic verified database/key backup bundles. |
| `auth.go`, `api.go` | First-run code, PBKDF2 passwords, hashed sessions, CSRF, proxy trust, role/IP controls, login lockout, last-admin guard, local offline access recovery, authenticated hub/agent APIs, embedded static UI and browser security headers. |
| `agent.go`, `docker.go`, `collector_linux.go`, `collector_windows.go`, `collector_other.go` | Linux host/Docker/systemd/HTTP/backup collection, Unix Socket Docker protocol, persistent agent identity, durable non-replayed commands, independent heartbeats during restart, bounded log reads, Docker/HTTP health verification. Windows hosts the hub but cannot run an agent. |
| `monitor.go`, `notify.go` | New-observation failure counting, offline/stale/host/container/unit/HTTP/backup alerts, maintenance/ack/recovery, separate bounded external HTTP probes, durable notification queue and Feishu/WeCom/Bark/SMTP/HMAC webhook delivery. |
| `web/index.html`, `web/app.js`, `web/app.css`, `web/icon.svg` | Responsive Chinese monitoring/settings/account interface, eight complete settings categories, manual restart confirmation and persistent receipts, first-run/login, mobile and dark layouts; no mocked production state or runtime CDN calls. |
| `web/lucide.min.js`, `web/lucide-LICENSE.txt`, `THIRD_PARTY_NOTICES.md` | Vendored Lucide 0.468.0 with original ISC notice and dependency attribution. |
| `store_test.go`, `api_test.go`, `docker_test.go`, `integration_linux_test.go`, `runtime_test.go`, `scripts/browser-check.cjs` | Storage/auth/API/job/alert/encryption/backup/migration tests; fake Docker protocol tests; Linux Unix Socket/collector/agent-loop/crash-recovery integration; opt-in real Docker restart/log integration; actual HTTPS rollback/restart verification; real hub/browser acceptance checks with isolated agent fixtures. |
| `go.mod`, `go.sum`, `package.json`, `package-lock.json` | Pinned Go runtime and development-only browser dependencies; no Node dependency for running the product. |
| `Dockerfile`, `.dockerignore`, `deploy/install.sh`, `deploy/*.service` | Optional hub image and Linux systemd installation assets, shipped without executing deployment. No Docker Socket mount for the hub. |
| `.github/workflows/ci.yml`, `.gitignore`, `.gitattributes`, `AGENTS.md`, `README.md`, `CUSTOMIZATIONS.md` | Verification/build gates, source hygiene, maintenance rules and Chinese operation/restore documentation. |

No business application is modified. No automatic business-container restart,
remote shell, Docker TCP exposure, production connection, deployment, image
publication or Release creation is included. Database-confirmed manual restart
is separately authorized per container. Started-without-healthcheck, healthy,
failed and uncertain outcomes remain distinct. Settings changes cancel queued
restarts; already dispatched actions cannot be reliably revoked.

### Verification before publication

Local Windows checks passed: `go vet ./...`, `go test -count=1 ./...`, JavaScript
syntax checks, Linux amd64/arm64 cross-builds and Linux test-binary compilation.
Browser acceptance passed against the real isolated hub, SQLite and APIs:
initialization, enrollment, permissions, queued/unchecked restart receipts,
database confirmation, actual local webhook test, viewer restrictions, all eight
settings groups at 1440/1060/390/320 px, dark theme, listener-port application,
data-directory migration and restart through the original bootstrap directory.
Desktop/mobile/dark screenshots were visually inspected. Temporary browser
processes and data are cleaned by the test harness.

This machine has CGO disabled and no available Docker daemon. Local race testing
was therefore not runnable, and no local test is represented as a real Docker
restart. GitHub CI supplies Linux race, real Docker, full agent-loop, browser,
image-build and three-platform build gates. CI run status must be verified on
the published commit before final delivery. Generated binaries, databases,
screenshots and test identities are excluded from source control.

The delivery uses a dedicated temporary checkout. After a verified GitHub push
and final checks, that exact checkout is removed at the user's request. Existing
user-owned checkouts, the originating repository and unrelated edits are kept.

### Final verification fixes

The first GitHub Linux run caught a missing explicit cancellation in a Linux-only
test's second agent lifecycle. The test now closes and waits for each lifecycle
and explicitly cancels both contexts. Final review also found that pending TLS
credential deletion could break rollback to an active HTTPS listener. Active
service metadata and encrypted active certificate copies now commit atomically,
remain separate from pending credentials, and are excluded from secret-status
responses. The active certificate remains in memory on apply failure and in the
database across process restarts. `runtime_test.go` verifies an actual trusted
HTTPS connection, occupied target port, cleared pending certificates, rollback,
and a second start from the same database.

The subsequent Linux race run passed the core, agent-loop and HTTPS tests, then
caught a real-Docker fixture issue: Docker's first image pull writes progress to
stderr, which had been combined with the container ID. The fixture now captures
stdout alone for the ID. Production collection uses the Docker HTTP API and is
unaffected by CLI pull output. The real-Docker check remains required in CI.

Real Docker then exposed a production transport timeout: Docker may spend longer
than ten seconds stopping a PID 1 process, but a fixed response-header timeout
was shorter than the authorized restart deadline. Restart POSTs now use their
configured command context; read-only Docker requests keep a separate ten-second
bound. Ambiguous failures still remain unknown and are never automatically
retried. The real container test verifies the complete stop/restart/health path.

Commit 530ffe4 passed Linux `go test -race -count=1 ./...`, including actual Docker
restart/health/logs, full agent lifecycle and HTTPS rollback. The remaining CI
failure was the floating runner upgrading to Ubuntu 26.04, unsupported by the
pinned Playwright release. All CI jobs now use supported Ubuntu 24.04 explicitly;
browser and build gates are retained.

## 2026-11-21: GitHub image publication and source-free deployment

Authorized scope: implement automatic GitHub container builds and publication so
servers can deploy and update from images without checking out source. Registry
publication is included; no production connection or server deployment is run.

- `.github/workflows/ci.yml`: publish GHCR images only for `main` and `v*` refs,
  after the existing verification and binary builds plus native AMD64/ARM64
  image tests pass. Use the built-in scoped `GITHUB_TOKEN`, OCI source/revision
  labels, `latest` on main only, full-commit tags and explicit version tags.
  Multi-platform builds use Buildx, cross-compilation and shared build caches;
  concurrent superseded runs for the same ref are cancelled. After pushing,
  inspect the image by registry digest, require both Linux platform entries
  and retain the actual registry manifest as an Actions artifact.
- `Dockerfile`: cross-compile for the requested Linux architecture and package
  the existing systemd installer and units alongside the binary. Keep the hub
  non-root with its original persistent path and no Docker Socket access.
- `scripts/image-check.sh`: verify real native container startup, UID 10001,
  SQLite creation, executable host-agent export, exact packaged installer/unit
  content and preservation of the identity key across container replacement.
  All test containers, volumes and export files are isolated and cleaned.
- `README.md`, `deploy/README.md`: document GHCR permissions, source-free hub
  deployment, host-agent extraction/enrollment/update, image tags and digests,
  pull-before-stop updates, persistent volumes, rollback, paired backups and
  offline access recovery. Runtime operator settings remain in the UI/database;
  no Compose, environment configuration or remote execution is introduced.

Local `go vet ./...`, `go test -count=1 ./...`, Actionlint 1.7.7, Linux shell
syntax checks and `git diff --check` passed. The local Docker daemon is
unavailable, so native image checks run on GitHub's Linux runners rather than
being claimed as local tests. Successful publication is gated on those checks;
the actual published workflow and registry manifests must be verified before
delivery.

The first workflow (Actions run 44912701282, commit 05a3a81) passed Linux
race/real-Docker/browser verification, all three binary builds, both native
architecture image checks (including agent export and persistent identity
reuse), and GHCR publication. An anonymous registry request returned HTTP 200
for `latest`, with both Linux architecture entries and index digest
`sha256:3467c8703db78b072a3d45befe89826b7b469adc2c113d4d689c3d7fe35a1c30`.
No package visibility or other GitHub access settings were changed. Registry
inspection is included in the final workflow so it also verifies pulls of the
published index rather than relying only on a successful build export.

## 2026-11-21: Compose behind an existing Nginx container

Authorized scope: optimize container deployment with Docker Compose, make the
panel available through a domain and Nginx rather than the server IP, and retain
source-free image deployment. The user confirmed an existing Nginx container.
No server is connected or deployed by this change.

- `deploy/compose.yaml`: an independent hub service with no host port mapping or
  host networking, a dedicated external proxy network and stable DNS alias, the
  existing external data volume, health checks, graceful shutdown, bounded logs,
  a read-only root filesystem, bounded temporary memory storage, dropped
  capabilities and no Docker Socket.
- `deploy/nginx-monitor.conf.example`, `deploy/nginx-default-deny.conf.example`:
  domain HTTPS proxying, HTTP redirection, IP/unknown-host/SNI rejection, Docker
  DNS re-resolution after hub replacement, and replacement of client-supplied
  forwarding headers. Existing named business virtual hosts are preserved;
  default-deny blocks must be merged with any existing default server.
- `auth.go`, `api.go`: first-run proxy configuration is authorized by the same
  one-use setup code and committed atomically with the administrator. Validate
  the proxy network, current peer, public origin and cross-origin request before
  use; rejected or replayed setup and normal login cannot change proxy trust.
  Existing installations keep their defaults and saved settings. Normal origin
  and CSRF checks remain enforced; proxy HTTPS sessions receive Secure cookies.
- `web/app.js`, `web/app.css`: optional first-run public URL and trusted-proxy
  fields, with an observed peer hint for an untrusted HTTPS reverse proxy.
  Daily configuration remains in the existing web settings and database.
- `Dockerfile`, `scripts/image-check.sh`: include and verify the complete deploy
  package in each image so the server exports deployment files without source.
- `api_test.go`, `scripts/browser-check.cjs`, `package.json`: verify atomic
  first-run authorization and rejection cases, trusted HTTPS cookies/login,
  initialization form behavior and narrow-screen layout, plus syntax checks.
- `scripts/compose-check.cjs`, `scripts/compose-test.yaml`,
  `.github/workflows/ci.yml`: native AMD64/ARM64 integration uses the actual
  Compose manifest, hub image and Nginx, with an isolated TLS certificate,
  network and volume. Check private ports, HTTPS setup/login, header forgery,
  origin protection, IP/Host/SNI rejection, other virtual-host access, persisted
  sessions and automatic DNS recovery after forcing a different container IP.
- `README.md`, `deploy/README.md`: source-free export, joining an existing proxy,
  domain/certificate/default-host setup, UI proxy trust, migration from the old
  host-network container, Compose updates/rollback/recovery and persistent data.
  Compose/Nginx configuration is deployment infrastructure explicitly requested
  here; application operator settings remain managed through the UI/database.

Local Go vet/tests, JavaScript syntax, Actionlint, production/test Compose
configuration and whitespace checks passed. Browser acceptance passed all prior
flows plus proxy setup and 320 px initialization layout; desktop/mobile setup
screenshots were inspected. The local Docker daemon remains unavailable. Native
Compose/Nginx checks are required in both architecture jobs before publication,
and the actual workflow and published registry revision are verified at delivery.
The host-agent installation remains native systemd so host resource, systemd and
backup observations retain their existing semantics and permissions.

The first native Nginx run passed domain/IP/SNI rejection, other virtual hosts,
HTTPS initialization, Secure cookies and origin checks. Its address-change
fixture then hit Docker's requirement that a static endpoint IP needs explicit
IPAM. The test now recreates its own empty network with the same automatically
selected subnet declared explicitly before reserving the old address. Production
network creation is unchanged; failed checks prevented image publication.

## 2026-11-21: Authorized server deployment for sysmonitor.yunhop.cc

The user explicitly authorized deployment on their server under
`~/system-monitor`, pulling images with Compose and reusing the existing Nginx.
No source checkout, additional Nginx container or business-service restart is
part of this deployment. SSH credentials were used interactively and are not
stored in project or deployment files.

- `/root/system-monitor/compose.yaml`: exported the deploy package from the
  published image, then adapted its hub service for the actual host Nginx with
  the single loopback binding `127.0.0.1:18080:18080`. Preserve the image's
  non-root UID/GID 10001, read-only root filesystem, dropped capabilities,
  bounded temporary storage/logs and health check. Created only the dedicated
  `system-monitor-proxy` network and external `system-monitor-data` volume.
  The unmodified packaged manifest is retained as `compose.image-example.yaml`.
- `/etc/nginx/conf.d/sysmonitor.conf` and
  `/etc/nginx/snippets/sysmonitor-proxy.conf`: add only the requested domain.
  Inspection established that the public proxy is the existing host systemd
  Nginx; the Nginx inside another application is unrelated. Reuse the existing
  wildcard Cloudflare Origin CA certificate and TLS snippet on port 8443,
  validate Host/SNI, replace forwarding headers, and omit query strings and
  request bodies from access logs. Keep existing TLS defaults and port 443
  ownership intact. Validate configuration before graceful reload.
- The observed Cloudflare routing for this new hostname currently uses HTTP
  origin port 80. The HTTP vhost accepts HTTPS edge requests only when the
  actual connection peer is in Cloudflare's published ranges, using
  `$realip_remote_addr` so global real-IP rewriting cannot confuse the check.
  Other HTTP requests redirect to the HTTPS domain. The origin TLS vhost is
  ready for a domain-scoped Cloudflare Full (strict), port 8443 rule; this
  deployment does not claim encrypted Cloudflare-to-origin traffic or change
  Cloudflare account rules. Copies of both new active Nginx files and the
  initial redirect-only vhost are retained in the deployment directory.
- `/root/system-monitor/SERVER-OPERATIONS.md`: document the actual topology,
  initialization URL and trusted gateway `172.22.0.1`, source-free updates,
  data/key backups, scoped encrypted-origin configuration, status/log checks
  and subsequent native-agent enrollment. No administrator account was created
  and no host agent was enrolled; first-run credentials remain user-selected.
  Deployment staging and one-off browser smoke files live only in ignored
  `artifacts/remote-deploy/`; no application source or packaged defaults change.

The server anonymously pulled index
`sha256:9f13ee1d6057a1ba8e3fb5e85493de7d6c3dc2eb5cfd0e053c7836dbb44f5bd7`,
with revision `99061a928b88d253f9555361b4bed2380f2c2636`. Compose reports the
hub healthy. Verified the actual external data mount, UID/GID, read-only root,
capability removal and loopback-only publication. Forced hub replacement and
verified the persistent identity key did not change and the public domain
continued to serve the initialization API without reloading Nginx.

Public HTTPS returns the real initialization page and healthy endpoint with
normal TLS verification; HTTP redirects to HTTPS. A connection from outside
the server to its IP on port 18080 fails. Forged Cloudflare/forwarding headers
on a direct HTTP connection still redirect, and wrong Host or unknown TLS SNI
does not reach the monitor. Desktop 1440 px and mobile 390 px browser smoke
checks passed, including the actual proxy hint and no horizontal overflow;
screenshots were visually inspected. Cloudflare's injected analytics beacon
is blocked by the existing CSP; no application assets or browser execution
failed, and the CSP was retained. Existing business container health/status
and the public main domain plus two origin virtual-host responses matched
their pre-deployment baseline. Final Nginx syntax and public health checks pass.

## 2026-11-22: Network traffic monitoring and anomaly notifications

Authorized scope: add traffic observations and configurable notifications for
possible DDoS or bandwidth anomalies. No server deployment, firewall changes,
Cloudflare account changes or business-application modifications are included.

- `model.go`, `network.go`, `network_linux.go`, `collector_linux.go`: per-server,
  database-managed interface selection, inbound/outbound Mbps and inbound packet
  thresholds, and a separate sustained period. Read Linux counters directly;
  auto-select and deduplicate IPv4/IPv6 default-route interfaces. Calculate rates
  with monotonic elapsed time, rebaseline on counter resets, interface identity
  changes and collection gaps, and bound selected/reported interfaces and rates.
  Thresholds default to disabled; existing server records retain their settings.
- `monitor.go`: reuse new-observation failure counting and existing durable
  notifications, acknowledgment, maintenance, repetition and recovery for traffic
  anomalies. Missing/partial rates interrupt pending traffic thresholds, retain
  active alerts without claiming recovery, and raise an availability warning
  when thresholds are enabled but traffic data remains unavailable.
- `store.go`: add a backward-compatible network history table attached to the
  existing samples with cascading retention, transactional writes, nullable old
  or unknown rates, and validation of agent traffic observations.
- `web/app.js`, `web/app.css`: add per-server traffic settings, overview speeds,
  detailed rates and interface drop/error rates, and receive/transmit trends with
  unknown samples shown as gaps. Reload trends when returning to server details
  from settings. Use the existing responsive UI and icons.
- `network_test.go`, `integration_linux_test.go`, `scripts/browser-check.cjs`:
  cover parsing, routing, rate calculation, resets, interface replacement/gaps,
  legacy settings/database upgrade, history retention, threshold duration and
  deduplication, missing-data behavior, notification queue integration, and real
  hub/browser configuration, charts and responsive layouts.
- `README.md`: document measurements, threshold tuning, paired hub/agent
  upgrades, detection latency, external availability checks and upstream DDoS
  protection. Monitoring does not itself mitigate or identify an attack.

Verification passed: Windows `go vet ./...`, `go test -count=1 ./...`, JavaScript
syntax checks, Linux AMD64 test-binary compilation and the complete test suite
executed in local WSL Ubuntu (including real Linux network counters and Unix
Socket agent integration), Linux ARM64 cross-build, and real hub/browser
acceptance of traffic configuration propagation, known/unknown history, chart
reloads and all nine settings groups at 1440/1060/390/320 px. Desktop traffic and
mobile traffic/settings screenshots were visually inspected. The opt-in real
Docker restart test was not enabled; no Docker behavior changes are included.
Whitespace checks passed. No production service or external protection settings
were changed, and no deployment or publication was performed.

## 2026-11-22: Automatic traffic baselines without operator thresholds

Authorized scope: replace manual traffic thresholds with automatic learning and
anomaly notifications so operators need not estimate bandwidth or packet rates.
This supersedes the manual-threshold behavior in the preceding traffic entry.
No deployment or changes to business applications or external defenses are run.

- `model.go`, `web/app.js`, `web/app.css`: enable automatic detection by default,
  remove numeric traffic settings, retain an on/off control and optional interface
  selection, and show learning progress and analysis state with normal reference
  rates. Existing server records inherit automatic mode without editing settings.
- `network_auto.go`, `monitor.go`, `store.go`: learn a robust range from accepted
  observations of the same interface set, with a minimum of 30 observations over
  30 minutes and a bounded 24-hour reference. Combine median, upper percentile,
  MAD and idle-host noise floors. Require three new high observations over at
  least 60 seconds, use hysteresis for recovery, and persist frozen incident
  references so sustained anomalies cannot train themselves into normality.
  Separate learning markers cascade with existing history retention. Maintenance
  does not train the baseline; configured, observed backup activity suppresses
  only a new outbound anomaly, while inbound and existing anomalies remain checked.
  Unknown rates preserve active incidents and interrupt pending alerts. Existing
  notification, acknowledgment, maintenance and recovery semantics are reused.
- `network_auto_test.go`, `network_test.go`, `scripts/browser-check.cjs`: verify
  learning, noise floors, isolated spikes, hysteresis, backup handling, duplicate
  observations, notification/recovery, interface changes, unknown samples,
  maintenance exclusions and a persistent incident after history expiry/restart.
  Browser checks verify default automatic mode, no numeric traffic inputs,
  configuration propagation, on/off behavior and actual learning status.
- `README.md`: replace threshold-tuning instructions with automatic behavior,
  learning time, algorithm details and limitations, including initial learning
  during an attack and legitimate large changes in demand. Notification channel
  credentials and the notification switch still need the operator's selection.

Verification passed: Windows `go test -count=1 ./...`, `go vet ./...`, JavaScript
syntax checks, Linux AMD64 test compilation and the complete test suite in WSL
Ubuntu, and Linux ARM64 cross-build. Real hub/browser acceptance passed automatic
defaults, learning status, absence of numeric traffic inputs, saved on/off and
interface configuration, charts and all nine settings groups at four widths.
Desktop monitoring and mobile automatic-settings screenshots were visually
inspected. Whitespace checks passed. The opt-in real Docker test was not run;
Docker behavior was not changed. No publication or deployment was performed.

## 2026-11-22: Publish automatic traffic monitoring to GitHub

The user explicitly requested a GitHub submission. Commit and push the complete
traffic collection, automatic baselines, notifications, responsive UI, tests and
documentation to the repository's existing `main` branch. Preserve the unrelated
pre-existing local server-deployment ledger entry without including it in this
feature commit. The local verification recorded above applies to this source.
The existing GitHub workflow verifies Linux race/real-Docker/browser behavior,
platform builds and native images before publishing AMD64/ARM64 GHCR images.
Verify its result after pushing. No production server deployment is authorized
or performed by this publication request.

## 2026-11-22: Administrator-triggered agent updates in the web interface

Authorized scope: add a manual update button, automatic package transfer and
verification, progress/results and supervised recovery to the existing monitor.
No server connection, production configuration change, restart or deployment is
included. Preserve the unrelated pre-existing deployment ledger above.

- `agent_update*.go`, `agent.go`, `collector_linux.go`, `model.go`, `store.go`,
  `api.go`, `main.go`: report architecture/build/digest/update capability; expose
  administrator/CSRF-protected, immutable-target update tasks and authenticated
  package downloads using the existing outbound agent connection. Persist tasks,
  receipts and audit records, prevent duplicate/incompatible updates and overlap
  with container operations, preserve uncertain outcomes and confirm success only
  from a fresh target-binary sample. Transfers require verified HTTPS except for
  local loopback development; downloads accept no custom URL, shell or SSH data.
  Verify bounded size, digest, ELF architecture and build information before
  atomic replacement. The stable supervisor restores a verified old executable
  after startup failure or a two-minute confirmation timeout. Heartbeats continue
  during package transfers; identities and operator settings remain in SQLite.
- `deploy/install.sh`, `deploy/system-monitor-agent.service`: bootstrap a fixed
  supervisor with a dedicated writable managed-binary directory under the existing
  agent directory. Preserve the data directory and systemd restrictions. Existing
  agents require this one-time manual bootstrap before the update button works.
- `Dockerfile`, `.github/workflows/ci.yml`, `scripts/image-check.sh`: package both
  Linux architectures in hub images, inject the commit revision, verify packaged
  artifacts and require a native root-isolated self-update/rollback test in CI.
- `web/app.js`, `web/app.css`: version comparison, explicit update confirmation,
  disabled/legacy/offline states, update progress and durable results in server
  details/settings, using existing authentication, icons and responsive layouts.
- `agent_update_test.go`, `agent_update_linux_test.go`,
  `testdata/agent-update-crash/main.go`, `scripts/browser-check.cjs`: cover access
  control, target pinning, cross-server isolation, non-replay, expiry/cancellation,
  actual executable replacement, corrupt downloads, startup rollback, identity
  preservation and browser update/receipt flows with isolated test fixtures.
- `README.md`, `deploy/README.md`: document one-time bootstrap, normal web updates,
  package/platform behavior, recovery and independent hub/agent lifecycles.

Verification passed: Windows Go tests/vet and JavaScript syntax checks; Linux
AMD64 test compilation and the complete suite in isolated WSL Ubuntu as root,
including actual updates, corrupt-transfer rejection, startup-crash rollback and
confirmation-timeout rollback; Linux ARM64 cross-build; real hub/API/browser
acceptance of update confirmation, authenticated package checksum, durable success,
viewer restrictions and all nine settings groups at 1440/1060/390/320 px.
Desktop and 320 px update screenshots were inspected. Actionlint, Linux shell
syntax and whitespace checks passed. Local Docker and Linux race runs were not
available; the existing native image/Compose checks and added root-isolated race
integration remain publication gates in GitHub CI.

Use the user's earlier GitHub-submission authorization for the completed feature
and existing image-publication workflow. Verify CI and registry results after
pushing. This does not authorize production deployment or the one-time bootstrap
on the user's server. Preserve the unrelated local deployment ledger entry.

## 2026-11-26: Add per-container CPU and memory sampling

The user requested resource usage in the per-container monitoring table and a
clear comparison with host totals. This change is source-only; it does not
authorize publishing an image or updating the production monitor.

- `docker.go`, `collector_linux.go`: query Docker's one-shot `stats` endpoint
  over the existing Unix socket for running containers. Keep CPU counters in
  the native agent collector so CPU rates are calculated across consecutive
  samples. CPU is normalized against total host CPU capacity (all host cores
  equal 100%). Memory reports a cache-adjusted working set, the container
  cgroup limit, the percentage of that limit, and the percentage of host
  physical memory. A missing or first sample remains explicitly unavailable.
- `model.go`, `store.go`: extend the authenticated snapshot schema with the
  resource fields and reject non-finite or out-of-range percentages at the hub.
  Existing agents and snapshots remain compatible; they show unavailable
  resource values until the agent is updated.
- `web/app.js`, `web/app.css`: show CPU and memory usage for each container, plus a valid
  sampled-container total using the host-relative CPU and host-memory
  percentages. Explain in the table summary that host processes, kernel memory,
  shared pages and containers without a valid sample are outside that total.
- `docker_test.go`, `store_test.go`, `scripts/browser-check.cjs`: cover Docker one-shot stats,
  CPU counter deltas, cache-adjusted memory, counter resets, first-sample
  behavior and the browser table/aggregate display.

The displayed container totals are comparable to host percentages but are not
expected to equal them. Host CPU and memory also include non-container host
work, kernel work, Docker overhead, page cache and shared memory; CPU and
memory sampling windows can differ. Container memory percentages are limit-based
and therefore must never be summed as a host percentage.

## 2026-12-02: Host CPU and memory peaks for capacity assessment

The user requested host CPU/memory peaks to assess purchased capacity. This is
an independent monitor change on the existing `main` branch. No publication,
production deployment, server restart, agent enrollment or business change is
included in this request.

- `resource_peaks.go`, `store.go`: aggregate all retained samples in bounded
  24-hour, 7-day or 30-day windows rather than the latest 120 chart points.
  Return peak percentages, deterministic timestamps, arithmetic sample means,
  valid counts, actual observation bounds, gaps and retention limits. Add
  cascading per-sample host capacity/validity metadata transactionally with
  existing history. Preserve legacy percentages without inventing historical
  byte/core capacities, skip known failed/invalid resources rather than treating
  them as zero, and identify recorded capacity changes. Existing agent reports
  already contain the required data; no agent upgrade or re-enrollment is needed.
- `api.go`: expose the bounded, authenticated read-only resource summary to
  both administrator and viewer accounts. Reject invalid ranges and missing
  servers, and return an explicit error on database failure.
- `web/app.js`, `web/app.css`: add an unframed host peak section to server
  details with segmented period selection, peak times, sample means, observed
  CPU cores/memory amounts, incomplete-history and offline states. Retain normal
  current metrics, show loading/empty/error states and discard late responses
  after navigation or period changes. Keep compact responsive/dark layouts.
- `resource_peaks_test.go`, `scripts/browser-check.cjs`: cover full-window
  aggregation beyond 120 points, period/retention boundaries, ties, other-server
  isolation, invalid/zero samples, gaps, legacy upgrades, capacity changes,
  database persistence and cascading cleanup, authenticated viewer access, and
  actual browser period selection/display at desktop and mobile widths.
- `README.md`: document resource units, legacy compatibility, retention and
  observation requirements, and why sample peaks/means alone cannot guarantee
  that downsizing is safe.

Verification passed: Windows `go test -count=1 ./...`, `go vet ./...`, JavaScript
syntax checks, the resource tests executed natively in WSL Ubuntu, Linux AMD64
test-binary compilation and Linux ARM64 cross-build. The full real-hub browser
suite passed period selection, peak values, unavailable/empty states, viewer
access, data migration/restart persistence and layouts at 1440/1060/390/320 px.
Desktop, 320 px and dark screenshots were visually inspected. A loopback-only
local preview uses separate ignored data and explicitly simulated observations;
it does not connect to production. No Docker daemon integration or race test was
run for this change; Docker/agent collection behavior is unchanged. No Git push,
registry publication or production deployment was performed.

## 2026-12-02: Publish host resource peaks to GitHub

The user explicitly requested submitting the completed host resource feature to
GitHub. Commit its source, tests, documentation and ledger directly to the
existing `main` branch and use the established gated GHCR publication workflow;
do not create another feature branch. Check the workflow and published image
revision after pushing. The local verification above applies. This authorization
does not include connecting to or updating production servers, restarting agents,
or changing production data.

## 2026-12-21: Monthly traffic quota demo

The user requested a demo before implementation of calendar-month traffic usage
and threshold notifications. This source-only preview is intentionally not the
production feature and does not change the database, APIs, collectors or
notification workers.

- `web/monthly-traffic-demo.html`, `web/monthly-traffic-demo.js`: add an
  interactive, responsive preview served at `/monthly-traffic-demo.html`.
  The preview now follows the existing `运行监控`、`事件与操作` and `系统设置`
  navigation as one whole shell. The monitor starts with a server list; opening
  one server reveals its detail-page network area with month (default), recent
  7-day and previous-month ranges, inbound/outbound/combined totals, and the
  server-specific monthly alert form. Server detail only selects which global
  notification channels to use; channel configuration remains in the global
  `系统设置 → 通知渠道` page. It uses sample data and simulated save/test
  actions only; it never writes service state.

No configuration or production behavior changed. No automated tests were added
for this isolated preview; JavaScript syntax verification is the applicable
check before review.

## 2026-12-21: Monthly traffic monitoring implementation

The user approved the latest demo for production implementation. This change
adds per-server calendar-month traffic accounting and threshold notifications;
it does not connect to or deploy any server.

- `network.go`, `network_linux.go`, `model.go`: carry interface byte counters
  and per-sample counter deltas in authenticated agent snapshots. Counter
  resets remain unavailable rather than being counted as usage. Older probes
  that only report rates receive a bounded interval estimate during migration.
- `store.go`: add additive SQLite columns for traffic deltas, per-interface
  usage and notification-channel routing. Aggregate current month, previous
  month and recent seven-day usage in the configured service timezone, with
  daily points and per-interface totals. Existing databases remain readable.
- `model.go`, `api.go`, `monitor.go`, `notify.go`: add per-server monthly quota,
  threshold, inbound/outbound/combined scope and channel selection. Add the
  authenticated `/api/traffic` read endpoint, selected-channel test delivery,
  global notification channel allow-listing and a monthly threshold alert that
  uses the existing durable notification outbox.
- `web/app.js`, `web/app.css`: integrate monthly traffic controls, quota
  progress, daily trend, interface breakdown and per-server reminder settings
  into the existing server detail page. System notification settings now
  expose the global channel allow-list; credentials remain managed by the
  existing channel forms.
- `traffic_test.go`: cover counter deltas, monthly aggregation and alerting,
  and deduplicated channel routing.

Verification: `go test ./...`, `node --check web/app.js`, and the complete
Playwright browser suite passed. No deployment or production connection was
performed.

## 2026-12-21: Production rollout compatibility recovery

After the approved update, the managed agent on the production host was at
revision `553410c` while the monitoring hub image was still at `952e455`.
The older hub strictly rejected the new byte-counter fields in the agent poll
payload, returning HTTP 400; the agent therefore stayed running but the hub
reported its samples as stale or offline. The GHCR `latest` image had not
advanced because its publication workflow failed the browser gate.

The hub image was built locally from the same `553410c` source, the monitoring
container alone was recreated while preserving its external data volume, and
the agent was verified to resume sampling with inbound/outbound byte deltas
persisted. Future rollouts must publish and deploy the hub image first, verify
its revision and health, and only then update managed agents. Do not manually
replace an agent with a revision newer than the hub.

## 2026-12-21: Precise time-range traffic ledger

The user requested that traffic totals for any selected time range be based on
the server's kernel counters rather than rate estimates or retained metric
rows. This source change is not a deployment authorization.

- `network.go`, `network_linux.go`, `collector_linux.go`, `model.go`: carry the
  start/end of each counter interval and explicitly mark counter availability
  and completeness. Resets, interface changes, missing probes and long gaps
  become incomplete intervals instead of fabricated bytes.
- `store.go`: add the durable `traffic_ledger` table with idempotent interval
  keys, independent traffic retention (`storage.trafficDays`, default 400
  days), exact range aggregation, coverage/missing metadata and a clearly
  labeled compatibility estimate for databases written before the ledger.
  Ordinary metric pruning no longer removes precise traffic intervals.
- `api.go`: support `/api/traffic` custom `start`/`end` values (Unix seconds,
  RFC3339 or service-timezone local date/time) in addition to month/7-day/
  previous-month and since-boot ranges.
- `monitor.go`, `web/app.js`, `web/app.css`: expose completeness warnings,
  custom range controls and the independent traffic retention setting. Alerts
  use known traffic as a lower bound and identify incomplete coverage.
- `traffic_test.go`, `network_test.go`: cover idempotent exact intervals,
  reset/gap coverage, metric-pruning independence and interface-set changes.
- `README.md`: document custom ranges, counter-interval completeness, retention
  and the explicit legacy-estimate limitation.

## 2026-12-21: Since-boot counter total correction

The first since-boot view exposed only post-upgrade ledger intervals because
the pre-upgrade probe had no counter-delta boundaries. The since-boot view now
uses the current selected-interface kernel cumulative counters when the updated
probe reports them, so traffic before the probe upgrade is included. It keeps
the interface-reset caveat visible and falls back to the interval ledger only
when cumulative counters are unavailable.

Verification: `go test ./...`, `go vet ./...`, and `node --check web/app.js`.

## 2026-12-21: Traffic unit display

`web/app.js` now switches traffic values at 1024 GB from the existing decimal
GB display to TB (1024 GB = 1 TB), keeping large since-boot totals readable
while preserving the underlying byte values.

## 2026-12-22: Migration-safe reverse-proxy trust

The monitor's persistent service settings previously stored the Docker bridge
gateway as a literal trusted proxy (the old host had `172.21.0.1`, while the
new host used `172.22.0.1`). The browser could load the page, but HTTPS writes
through Nginx were interpreted as HTTP and failed same-origin validation.

`auth.go` now accepts the explicit `auto` trusted-proxy token. It trusts only
loopback or a private/link-local peer on one of the monitor container's local
interface networks; public peers are never accepted. This keeps the setting
portable when a dedicated Docker proxy network or its gateway changes during a
migration. The deployment guide requires that the proxy network contain only
the monitor and reverse proxy. Existing deployments should set the service's
trusted proxies to `auto` once, then preserve that value with the data volume.

The current monitor deployment was rebuilt from this source as local image
`system-monitor:migration-auto-trust`; its persistent service setting is now
`trustedProxies=auto`. A future migration must carry this image (or deploy a
published image containing this change) before reusing the data volume.
