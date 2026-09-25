import { createServer } from "node:http";

const maxBodyBytes = 16 * 1024;
const events = [];
const loopbackAddresses = new Set(["127.0.0.1", "::1", "::ffff:127.0.0.1"]);

const server = createServer(async (request, response) => {
  response.setHeader("cache-control", "no-store");
  if (!loopbackAddresses.has(request.socket.remoteAddress || "")) {
    response.writeHead(403).end();
    return;
  }
  if (request.method === "GET" && request.url === "/__observer/events") {
    response.writeHead(200, { "content-type": "application/json; charset=utf-8" });
    response.end(JSON.stringify({ events }));
    return;
  }
  if (request.method === "POST" && request.url === "/fail") {
    request.resume();
    response.writeHead(503).end("acceptance receiver failure");
    return;
  }
  if (request.method === "POST" && request.url === "/redirect") {
    request.resume();
    response.writeHead(302, { location: `http://127.0.0.1:${server.address().port}/events` }).end();
    return;
  }
  if (request.method === "POST" && request.url === "/timeout") {
    request.resume();
    request.on("end", () => {
      const timer = setTimeout(() => {
        if (!response.destroyed) response.writeHead(204).end();
      }, 5000);
      response.on("close", () => clearTimeout(timer));
    });
    return;
  }
  if (request.method !== "POST" || request.url !== "/events") {
    response.writeHead(404).end();
    return;
  }

  const chunks = [];
  let bodyBytes = 0;
  for await (const chunk of request) {
    bodyBytes += chunk.length;
    if (bodyBytes > maxBodyBytes) {
      response.writeHead(413).end();
      return;
    }
    chunks.push(chunk);
  }
  let event;
  try {
    event = JSON.parse(Buffer.concat(chunks).toString("utf8"));
  } catch {
    response.writeHead(400).end();
    return;
  }
  if (!event || typeof event !== "object" || Array.isArray(event) || typeof event.eventId !== "string" || typeof event.eventType !== "string") {
    response.writeHead(400).end();
    return;
  }
  events.push(event);
  if (events.length > 100) events.shift();
  response.writeHead(204).end();
});

server.listen(0, "127.0.0.1", () => {
  const address = server.address();
  process.stdout.write(`READY ${address.port}\n`);
});

for (const signal of ["SIGINT", "SIGTERM"]) {
  process.on(signal, () => server.close(() => process.exit(0)));
}
