/** Use only claims returned by openid-client after its grant validation.
 * OAuth expires_in describes the access token, not the ID token we forward.
 */
export function idTokenExpiry(claims: { exp?: unknown } | undefined): Date | null {
  const exp = claims?.exp;
  if (typeof exp !== "number" || !Number.isFinite(exp)) return null;
  const date = new Date(exp * 1000);
  return Number.isFinite(date.getTime()) && date.getTime() > Date.now() ? date : null;
}
