/** Login may return only to an application page, never an external URL or another login. */
export function loginReturn(value: unknown): string | undefined {
  if (typeof value !== "string" || !value.startsWith("/") || value.startsWith("//") || /[\\\u0000-\u001f\u007f]/.test(value)) return undefined;
  const base = "https://poncis.invalid";
  try {
    const url = new URL(value, base);
    if (url.origin !== base || !/^\/(overview|projects|project-sets|members|settings|site-admin)(\/|$)/.test(url.pathname)) return undefined;
    return `${url.pathname}${url.search}${url.hash}`;
  } catch {
    return undefined;
  }
}
