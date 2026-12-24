;(function () {
  var p
  try {
    p = localStorage.getItem("observebase-theme")
  } catch {
    p = null
  }
  var dark =
    p === "system"
      ? window.matchMedia("(prefers-color-scheme: dark)").matches
      : p !== "light"
  document.documentElement.classList.toggle("dark", dark)
  document.documentElement.style.colorScheme = dark ? "dark" : "light"
})()
