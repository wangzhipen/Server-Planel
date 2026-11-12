// What the system settings sections share: small field helpers and the version.


export const field = "h-10 w-full rounded-md border bg-background px-3 text-sm";

export function text(error: unknown) {
  return error && typeof error === "object" && "message" in error ? String((error as { message: unknown }).message) : String(error);
}

/** "1.0.0-rc.1" and "v1.0.0-ab12cd3-r368" → "1.0.0-rc.1 (r368)"; without a product version, the build version. */
export function productVersion(product?: string, build?: string) {
  const number = /-(r\d+)(\+|$)/.exec(String(build || ""))?.[1];
  if (!product) return build || "";
  return number ? `${product} (${number})` : product;
}
