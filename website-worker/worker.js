// meshdisk.com: one address for search engines – www and plain http are redirected
// permanently to https://meshdisk.com, everything else is served from the static files.
export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.hostname !== "meshdisk.com" || url.protocol !== "https:") {
      url.hostname = "meshdisk.com";
      url.protocol = "https:";
      url.port = "";
      return Response.redirect(url.toString(), 301);
    }
    return env.ASSETS.fetch(request);
  },
};
