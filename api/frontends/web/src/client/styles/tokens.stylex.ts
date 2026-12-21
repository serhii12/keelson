import * as stylex from "@stylexjs/stylex";

const DARK = "@media (prefers-color-scheme: dark)";

export const color = stylex.defineVars({
  bg: { default: "hsl(214 30% 97%)", [DARK]: "hsl(218 26% 8%)" },
  surface: { default: "hsl(0 0% 100%)", [DARK]: "hsl(218 22% 12%)" },
  sunken: { default: "hsl(214 28% 93%)", [DARK]: "hsl(218 26% 6%)" },
  ink: { default: "hsl(214 40% 14%)", [DARK]: "hsl(210 30% 93%)" },
  ink2: { default: "hsl(212 20% 34%)", [DARK]: "hsl(212 18% 74%)" },
  ink3: { default: "hsl(211 14% 48%)", [DARK]: "hsl(212 12% 58%)" },
  line: { default: "hsl(212 24% 88%)", [DARK]: "hsl(216 18% 21%)" },
  accent: { default: "hsl(222 64% 44%)", [DARK]: "hsl(219 82% 70%)" },
  accentInk: { default: "hsl(224 70% 30%)", [DARK]: "hsl(218 90% 84%)" },
  accentSoft: { default: "hsl(217 100% 95%)", [DARK]: "hsl(222 40% 19%)" },
  onAccent: { default: "hsl(0 0% 100%)", [DARK]: "hsl(220 40% 10%)" },
  good: { default: "hsl(150 50% 30%)", [DARK]: "hsl(146 50% 60%)" },
  bad: { default: "hsl(356 62% 45%)", [DARK]: "hsl(0 80% 72%)" },
  shadowTint: { default: "214deg 40% 12%", [DARK]: "220deg 60% 2%" },
});

export const space = stylex.defineVars({
  s1: "4px",
  s2: "8px",
  s3: "12px",
  s4: "16px",
  s5: "24px",
  s6: "32px",
  s7: "48px",
  s8: "64px",
  s9: "96px",
});

export const font = stylex.defineVars({
  body: '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Noto Sans", sans-serif',
  mono: 'ui-monospace, Menlo, Consolas, "Liberation Mono", monospace',
  size12: "12px",
  size14: "14px",
  size16: "16px",
  size20: "20px",
  size24: "24px",
  size30: "30px",
});

export const radius = stylex.defineVars({
  control: "6px",
  card: "10px",
  pill: "999px",
});

export const shadow = stylex.defineVars({
  raised: `0 1px 3px hsl(${color.shadowTint} / 12%), 0 1px 2px hsl(${color.shadowTint} / 24%)`,
  overlay: `0 10px 20px hsl(${color.shadowTint} / 15%), 0 3px 6px hsl(${color.shadowTint} / 10%)`,
});
