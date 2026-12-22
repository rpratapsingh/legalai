export type Theme = "light" | "dark";

/** Light unless this person chose dark on this computer. Only the word "dark" is
 *  kept in the browser, never anything about a client. */
export const savedTheme = (): Theme => {
  try {
    return localStorage.getItem("theme") === "dark" ? "dark" : "light";
  } catch {
    return "light";
  }
};

export function applyTheme(theme: Theme) {
  document.documentElement.dataset.theme = theme;
  try {
    localStorage.setItem("theme", theme);
  } catch {
    /* private window: it lasts until the page closes */
  }
}
