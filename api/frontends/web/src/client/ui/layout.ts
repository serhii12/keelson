import * as stylex from "@stylexjs/stylex";

import { color, space } from "../styles/tokens.stylex.ts";

export const layout = stylex.create({
  row: { alignItems: "center", display: "flex", flexWrap: "wrap", gap: space.s3 },
  between: { justifyContent: "space-between" },
  stack: { display: "grid", gap: space.s3 },
  list: { display: "grid", gap: space.s2, listStyle: "none", margin: 0, padding: 0 },
  link: {
    color: color.accent,
    fontWeight: 600,
    outlineColor: color.accent,
    outlineOffset: "2px",
    outlineStyle: { default: "none", ":focus-visible": "solid" },
    outlineWidth: "2px",
    textDecorationLine: { default: "none", ":hover": "underline" },
  },
});
