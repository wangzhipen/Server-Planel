/** The host module a section sits under: software and Compose are tabs of 应用. */
export const moduleSectionOf = (section: string) => (section === "software" || section === "compose" ? "apps" : section);
