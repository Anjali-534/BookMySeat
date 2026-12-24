// App theme: change colours, radius, spacing and fonts here only.
// Kept in step with apps/web/src/theme/tokens.css (same brand palette).
export const colors = {
  primary: "#5b3df5",
  primaryPressed: "#4a2ee0",
  primaryFg: "#ffffff",
  accent: "#ff6b4a",

  bg: "#f7f7fa",
  surface: "#ffffff",
  ink: "#16161d",
  muted: "#6b6b7b",
  line: "#e6e6ee",

  danger: "#d92d20",
  success: "#12805c",
  warning: "#b54708",
} as const;

export const radius = { sm: 8, btn: 10, card: 16, pill: 999 } as const;

export const spacing = { xs: 4, sm: 8, md: 12, lg: 16, xl: 24, xxl: 32 } as const;

/** undefined = platform default system font. Load custom fonts with expo-font and set names here. */
export const fonts = {
  regular: undefined as string | undefined,
  medium: undefined as string | undefined,
  bold: undefined as string | undefined,
};

export const type = {
  title: { fontSize: 26, fontWeight: "700" as const, color: colors.ink, fontFamily: fonts.bold },
  heading: { fontSize: 18, fontWeight: "600" as const, color: colors.ink, fontFamily: fonts.medium },
  body: { fontSize: 15, color: colors.ink, fontFamily: fonts.regular },
  caption: { fontSize: 13, color: colors.muted, fontFamily: fonts.regular },
};

export const theme = { colors, radius, spacing, fonts, type };
export default theme;
