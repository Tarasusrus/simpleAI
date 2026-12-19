import { getAnalytics } from "./api.js";
import { headline, spending } from "./monitor.js";
const link = document.querySelector("#finance-summary");
async function update() {
  try {
    const { journal: j, snapshot: s } = await getAnalytics();
    if (!s?.limits) return;
    link.textContent = headline(j, s) + "  →";
    link.classList.toggle("over", spending(j, s).left < 0);
    link.hidden = false;
  } catch {
    link.hidden = true;
  }
}
update();
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) update();
});
