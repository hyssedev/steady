const refreshMs = 10000;

function focusBar(bar) {
  bar.parentElement.querySelector('[tabindex="0"]').tabIndex = -1;
  bar.tabIndex = 0;
  bar.focus();
}

function barPosition(bar) {
  const rows = [...document.querySelectorAll(".bars")];
  return [rows.indexOf(bar.parentElement), [...bar.parentElement.children].indexOf(bar)];
}

async function refresh() {
  // swapping the page would close a sort menu the visitor has open
  if (document.hidden || document.activeElement.matches(".sort select")) return;

  try {
    // keep the page the visitor is on
    const res = await fetch(location.pathname + location.search, { headers: { Accept: "text/html" } });
    if (!res.ok) return;

    const focused = document.activeElement.matches(".bars i") ? barPosition(document.activeElement) : null;
    const next = new DOMParser().parseFromString(await res.text(), "text/html");
    document.querySelector(".wrap").innerHTML = next.querySelector(".wrap").innerHTML;

    if (focused) {
      const bar = document.querySelectorAll(".bars")[focused[0]]?.children[focused[1]];
      if (bar) focusBar(bar);
    }
  } catch {
    // keep showing the last good state while the server is unreachable
  }
}

document.addEventListener("keydown", (e) => {
  if (!e.target.matches(".bars i")) return;

  const bars = [...e.target.parentElement.children].filter((bar) => bar.checkVisibility());
  const i = bars.indexOf(e.target);
  const next = { ArrowLeft: i - 1, ArrowRight: i + 1, Home: 0, End: bars.length - 1 }[e.key];
  if (next === undefined || !bars[next]) return;

  e.preventDefault();
  focusBar(bars[next]);
});

document.addEventListener("change", (e) => {
  if (e.target.matches(".sort select")) e.target.form.submit();
});

setInterval(refresh, refreshMs);
