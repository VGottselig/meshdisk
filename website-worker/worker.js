// meshdisk.com: one address for search engines – www and plain http are redirected
// permanently to https://meshdisk.com, everything else is served from the static files.
// MeshDisk.appinstaller: Windows' App Installer needs Content-Length and Last-Modified, also for
// HEAD requests (otherwise error 0x80072F76); the static files have neither on HEAD.
export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.hostname !== "meshdisk.com" || url.protocol !== "https:") {
      url.hostname = "meshdisk.com";
      url.protocol = "https:";
      url.port = "";
      return Response.redirect(url.toString(), 301);
    }
    if (url.pathname === "/MeshDisk.appinstaller") {
      const r = await env.ASSETS.fetch(new Request(url, { method: "GET" }));
      if (!r.ok) return r;
      const body = await r.arrayBuffer();
      const headers = {
        "Content-Type": "application/appinstaller",
        "Content-Length": String(body.byteLength),
        "Last-Modified": env.DEPLOYED || new Date(0).toUTCString(),
        "Cache-Control": "no-cache",
      };
      return new Response(request.method === "HEAD" ? null : body, { headers });
    }
    return env.ASSETS.fetch(request);
  },
};
