const themes = ["system", "light", "dark"];

function applyTheme(theme) {
  if (theme === "light" || theme === "dark") {
    document.documentElement.dataset.theme = theme;
  } else {
    delete document.documentElement.dataset.theme;
  }
}

applyTheme(localStorage.getItem("theme"));

document.addEventListener("click", (e) => {
  if (!e.target.closest(".theme")) return;

  const current = document.documentElement.dataset.theme ?? "system";
  const next = themes[(themes.indexOf(current) + 1) % themes.length];

  applyTheme(next);
  localStorage.setItem("theme", next);
});
