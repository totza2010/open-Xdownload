/** Where the installed app's share target lands (?shared_url=&shared_text=&shared_title=); ?full=1 asks for the full app instead. */
export function isQuickShareLaunch(location: Pick<Location, "pathname" | "search"> = window.location) {
  const params = new URLSearchParams(location.search);
  return location.pathname.replace(/\/+$/, "") === "/preview" && params.get("full") !== "1" && ["shared_url", "shared_text", "shared_title"].some((name) => params.has(name));
}
