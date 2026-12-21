import * as stylex from "@stylexjs/stylex";
import { type ComponentProps, type ReactNode, useId } from "react";

import { color, font, radius, shadow, space } from "../styles/tokens.stylex.ts";

const WIDE = "@media (min-width: 1100px)";

const styles = stylex.create({
  page: {
    backgroundColor: color.bg,
    color: color.ink,
    fontFamily: font.body,
    fontSize: font.size16,
    lineHeight: 1.6,
    minHeight: "100svh",
    WebkitFontSmoothing: "antialiased",
  },
  column: {
    display: "grid",
    gap: space.s6,
    marginInline: "auto",
    maxWidth: "720px",
    paddingBlock: space.s7,
    paddingInline: space.s4,
    width: "100%",
  },
  shell: {
    display: "grid",
    gridTemplateColumns: { default: "minmax(0, 1fr)", [WIDE]: "minmax(0, 720px) 320px" },
    justifyContent: "center",
    columnGap: space.s4,
  },
  rail: {
    alignSelf: "start",
    paddingBlock: { default: `0 ${space.s7}`, [WIDE]: space.s7 },
    paddingInline: space.s4,
    position: { default: "static", [WIDE]: "sticky" },
    top: 0,
  },
  card: {
    backgroundColor: color.surface,
    borderRadius: radius.card,
    boxShadow: shadow.raised,
    display: "grid",
    gap: space.s4,
    padding: space.s5,
  },
  title: {
    fontSize: font.size30,
    fontWeight: 700,
    letterSpacing: "-0.02em",
    lineHeight: 1.15,
    overflowWrap: "anywhere",
  },
  subtitle: { fontSize: font.size20, fontWeight: 700, lineHeight: 1.3 },
  muted: { color: color.ink3, fontSize: font.size14 },
  button: {
    alignItems: "center",
    borderRadius: radius.control,
    borderWidth: 0,
    cursor: { default: "pointer", ":disabled": "not-allowed" },
    display: "inline-flex",
    fontFamily: font.body,
    fontSize: font.size14,
    fontWeight: 600,
    gap: space.s2,
    justifyContent: "center",
    minHeight: "44px",
    opacity: { default: 1, ":disabled": 0.6 },
    outlineColor: color.accent,
    outlineOffset: "2px",
    outlineStyle: { default: "none", ":focus-visible": "solid" },
    outlineWidth: "2px",
    paddingInline: space.s4,
  },
  primary: { backgroundColor: color.accent, color: color.onAccent },
  secondary: { backgroundColor: color.accentSoft, color: color.accentInk },
  danger: { backgroundColor: color.bad, color: color.onAccent },
  quiet: {
    backgroundColor: "transparent",
    color: color.ink3,
    textDecorationLine: "underline",
    textUnderlineOffset: "3px",
  },
  field: { display: "grid", gap: space.s1 },
  label: { fontSize: font.size14, fontWeight: 600 },
  input: {
    backgroundColor: color.surface,
    borderRadius: radius.control,
    borderWidth: 0,
    boxShadow: {
      default: `inset 0 0 0 1px ${color.line}`,
      ":focus": `inset 0 0 0 2px ${color.accent}`,
    },
    color: color.ink,
    fontFamily: font.body,
    fontSize: font.size16,
    minHeight: "44px",
    outlineStyle: "none",
    paddingInline: space.s3,
  },
  textarea: { paddingBlock: space.s2, resize: "vertical" },
  inputInvalid: { boxShadow: `inset 0 0 0 2px ${color.bad}` },
  error: { color: color.bad, fontSize: font.size14, fontWeight: 600 },
  alert: {
    backgroundColor: color.sunken,
    borderRadius: radius.control,
    color: color.ink2,
    fontSize: font.size14,
    paddingBlock: space.s3,
    paddingInline: space.s4,
  },
});

interface PageProps {
  readonly children: ReactNode;
  // aside sits beside the main column on wide screens and below it on narrow ones.
  readonly aside?: ReactNode;
}

export const Page = ({ children, aside }: PageProps) => (
  <div {...stylex.props(styles.page)}>
    {aside === undefined ? (
      <main {...stylex.props(styles.column)}>{children}</main>
    ) : (
      <div {...stylex.props(styles.shell)}>
        <main {...stylex.props(styles.column)}>{children}</main>
        <div {...stylex.props(styles.rail)}>{aside}</div>
      </div>
    )}
  </div>
);

export const Card = ({ children }: { readonly children: ReactNode }) => (
  <section {...stylex.props(styles.card)}>{children}</section>
);

export const Title = ({ children }: { readonly children: ReactNode }) => (
  <h1 {...stylex.props(styles.title)}>{children}</h1>
);

export const Subtitle = ({ children }: { readonly children: ReactNode }) => (
  <h2 {...stylex.props(styles.subtitle)}>{children}</h2>
);

export const Muted = ({ children }: { readonly children: ReactNode }) => (
  <p {...stylex.props(styles.muted)}>{children}</p>
);

export const Alert = ({ children }: { readonly children: ReactNode }) => (
  <p role="alert" {...stylex.props(styles.alert)}>
    {children}
  </p>
);

type ButtonProps = Omit<ComponentProps<"button">, "className" | "style"> & {
  readonly variant?: "primary" | "secondary" | "danger" | "quiet";
};

export const Button = ({ variant = "primary", type = "button", ...props }: ButtonProps) => (
  <button type={type} {...props} {...stylex.props(styles.button, styles[variant])} />
);

interface FieldProps {
  readonly id: string;
  readonly label: string;
  readonly error: string | undefined;
  readonly children: ReactNode;
}

const Field = ({ id, label, error, children }: FieldProps) => (
  <div {...stylex.props(styles.field)}>
    <label htmlFor={id} {...stylex.props(styles.label)}>
      {label}
    </label>
    {children}
    {error === undefined ? null : (
      <p id={`${id}-error`} {...stylex.props(styles.error)}>
        {error}
      </p>
    )}
  </div>
);

type TextFieldProps = Omit<ComponentProps<"input">, "className" | "style" | "id"> & {
  readonly label: string;
  readonly error?: string | undefined;
};

export const TextField = ({ label, error, ...props }: TextFieldProps) => {
  const id = useId();

  return (
    <Field id={id} label={label} error={error}>
      <input
        id={id}
        aria-invalid={error === undefined ? undefined : true}
        aria-describedby={error === undefined ? undefined : `${id}-error`}
        {...props}
        {...stylex.props(styles.input, error !== undefined && styles.inputInvalid)}
      />
    </Field>
  );
};

type TextAreaProps = Omit<ComponentProps<"textarea">, "className" | "style" | "id"> & {
  readonly label: string;
  readonly error?: string | undefined;
};

export const TextArea = ({ label, error, ...props }: TextAreaProps) => {
  const id = useId();

  return (
    <Field id={id} label={label} error={error}>
      <textarea
        id={id}
        aria-invalid={error === undefined ? undefined : true}
        aria-describedby={error === undefined ? undefined : `${id}-error`}
        {...props}
        {...stylex.props(styles.input, styles.textarea, error !== undefined && styles.inputInvalid)}
      />
    </Field>
  );
};

type SelectProps = Omit<ComponentProps<"select">, "className" | "style" | "id"> & {
  readonly label: string;
};

export const Select = ({ label, ...props }: SelectProps) => {
  const id = useId();

  return (
    <Field id={id} label={label} error={undefined}>
      <select id={id} {...props} {...stylex.props(styles.input)} />
    </Field>
  );
};
