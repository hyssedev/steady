const refreshMs = 10000;

async function refresh() {
  if (document.hidden) return;

  try {
    const res = await fetch("/", { headers: { Accept: "text/html" } });
    if (!res.ok) return;

    const next = new DOMParser().parseFromString(await res.text(), "text/html");
    document.querySelector(".wrap").innerHTML = next.querySelector(".wrap").innerHTML;
  } catch {
    // keep showing the last good state while the server is unreachable
  }
}

setInterval(refresh, refreshMs);
