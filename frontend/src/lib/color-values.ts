// Colours that are data rather than style: they are stored with a record or
// handed to the browser's colour picker, which takes hex values only. Styling
// uses the theme tokens (docs/ui-tokens.md).

/** Paper colours for what leaves the app (exported images, printed pages,
 * downloaded reports): they must read on white whatever theme is on screen. */
export const paperColors = { paper: "#ffffff", ink: "#111111", text: "#222222", muted: "#777777", rule: "#dddddd", shade: "#f5f5f5" };

/** The colour a new host tag starts with. */
export const defaultTagColor = "#2563eb";
