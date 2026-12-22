import { DurableObject, WorkerEntrypoint } from "cloudflare:workers";

const PORT = 18080;
const INACTIVITY_TIMEOUT_MS = 6 * 60 * 60 * 1000;
const STARTUP_TIMEOUT_MS = 45_000;
const ALARM_INTERVAL_MS = 5 * 60 * 1000;
const STATE_KEY = "state.bundle";

function containerUrl(request) {
  const url = new URL(request.url);
  const publicHost = url.host;
  const publicProtocol = url.protocol.slice(0, -1);
  url.hostname = "container";
  url.protocol = "http:";
  const forwarded = new Request(url, request);
  forwarded.headers.delete("host");
  forwarded.headers.delete("x-forwarded-host");
  forwarded.headers.delete("x-forwarded-proto");
  forwarded.headers.delete("x-forwarded-for");
  forwarded.headers.set("X-Forwarded-Host", publicHost);
  forwarded.headers.set("X-Forwarded-Proto", publicProtocol);
  const clientIP = request.headers.get("CF-Connecting-IP");
  if (clientIP) forwarded.headers.set("X-Forwarded-For", clientIP);
  return forwarded;
}

function stateKey(containerId) {
  return `${containerId}/${STATE_KEY}`;
}

export class StateGateway extends WorkerEntrypoint {
  async fetch(request) {
    if (request.url.endsWith("/state") === false) {
      return new Response("not found", { status: 404 });
    }
    const containerId = this.ctx.props?.containerId;
    if (!containerId) {
      return new Response("missing container scope", { status: 500 });
    }
    const key = stateKey(containerId);
    if (request.method === "GET") {
      const object = await this.env.STATE_BUCKET.get(key);
      if (!object) return new Response(null, { status: 404 });
      return new Response(object.body, {
        headers: {
          "Content-Type": "application/gzip",
          "Cache-Control": "no-store",
          ETag: object.httpEtag,
        },
      });
    }
    if (request.method === "PUT") {
      if (!request.body) return new Response("empty state bundle", { status: 400 });
      const lengthHeader = request.headers.get("Content-Length");
      const length = Number(lengthHeader);
      if (!Number.isSafeInteger(length) || length <= 0) {
        return new Response("state bundle length required", { status: 411 });
      }
      if (length > 90 * 1024 * 1024) {
        return new Response("state bundle too large", { status: 413 });
      }
      await this.env.STATE_BUCKET.put(key, request.body, {
        httpMetadata: { contentType: "application/gzip" },
        customMetadata: { containerId },
      });
      return new Response(null, { status: 204 });
    }
    return new Response("method not allowed", { status: 405 });
  }
}

export class MonitorContainer extends DurableObject {
  startPromise;
  gatewayInstalled = false;
  ready = false;

  async installStateGateway() {
    if (this.gatewayInstalled) return;
    await this.ctx.container.interceptOutboundHttp(
      "monitor-state",
      this.ctx.exports.StateGateway({ props: { containerId: this.ctx.id.toString() } }),
    );
    this.gatewayInstalled = true;
  }

  async waitUntilReady() {
    const deadline = Date.now() + STARTUP_TIMEOUT_MS;
    const port = this.ctx.container.getTcpPort(PORT);
    while (Date.now() < deadline) {
      try {
        const response = await port.fetch("http://container/healthz");
        if (response.ok) {
          this.ready = true;
          return;
        }
      } catch {
        // The image can take a few seconds to start after start() returns.
      }
      await new Promise((resolve) => setTimeout(resolve, 250));
    }
    throw new Error("system-monitor container did not become ready");
  }

  async watchContainer() {
    try {
      await this.ctx.container.monitor();
    } catch (error) {
      console.error("system-monitor container exited with an error", error);
    } finally {
      this.gatewayInstalled = false;
      this.ready = false;
    }
  }

  async ensureContainer() {
    await this.installStateGateway();
    if (this.ctx.container.running) {
      await this.ctx.container.setInactivityTimeout(INACTIVITY_TIMEOUT_MS);
      if (!this.ready) await this.waitUntilReady();
      await this.ctx.storage.setAlarm(Date.now() + ALARM_INTERVAL_MS);
      return;
    }
    if (!this.startPromise) {
      this.startPromise = (async () => {
        // The hub performs configured HTTP probes and notification delivery.
        // Keep the private monitor-state host intercepted while allowing those
        // explicitly configured outbound HTTPS requests to reach the Internet.
        this.ctx.container.start({
          image: this.ctx.container.images.base,
          instance: "basic",
          enableInternet: true,
        });
        await this.ctx.container.setInactivityTimeout(INACTIVITY_TIMEOUT_MS);
        await this.waitUntilReady();
        await this.ctx.storage.setAlarm(Date.now() + ALARM_INTERVAL_MS);
        this.ctx.waitUntil(this.watchContainer());
      })()
        .catch((error) => {
          this.gatewayInstalled = false;
          this.ready = false;
          throw error;
        })
        .finally(() => {
          this.startPromise = undefined;
        });
    }
    await this.startPromise;
  }

  async fetch(request) {
    await this.ensureContainer();
    return this.ctx.container.getTcpPort(PORT).fetch(containerUrl(request));
  }

  async alarm() {
    try {
      await this.ensureContainer();
    } catch (error) {
      console.error("failed to restart system-monitor from alarm", error);
    } finally {
      await this.ctx.storage.setAlarm(Date.now() + ALARM_INTERVAL_MS);
    }
  }
}

export default {
  async fetch(request, env) {
    const id = env.MONITOR.idFromName("singleton");
    return env.MONITOR.get(id).fetch(request);
  },
};
