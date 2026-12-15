import { beforeEach, afterEach, describe, expect, it, vi } from "vitest";
import { NextRequest } from "next/server";
const mocks = vi.hoisted(() => ({ grant: vi.fn(), query: vi.fn(), create: vi.fn(), clear: vi.fn() }));
vi.mock("next/headers", () => ({ cookies: async () => ({ get: () => ({ value: JSON.stringify({ state: "state", nonce: "nonce", verifier: "verifier", provider: "demo" }) }), delete: mocks.clear }) }));
vi.mock("@/lib/oidc", () => ({ getConfig: async () => ({}), parseProvider: () => "demo", client: { authorizationCodeGrant: mocks.grant } }));
vi.mock("@/lib/db", () => ({ pool: { query: mocks.query } }));
vi.mock("@/lib/session", () => ({ createSession: mocks.create }));
import { GET } from "./route";
const now = 1_800_000_000;
const request = () => new NextRequest("https://app.example/api/auth/callback?code=code&state=state");
beforeEach(() => {
  vi.clearAllMocks();
  vi.spyOn(Date, "now").mockReturnValue(now * 1000);
  vi.spyOn(console, "log").mockImplementation(() => {});
  vi.spyOn(console, "error").mockImplementation(() => {});
  mocks.query.mockResolvedValue({ rows: [{ id: "user" }] });
});
afterEach(() => vi.restoreAllMocks());
describe("ID token expiry at login", () => {
  it.each([30, 7200, undefined])("uses validated exp, not access lifetime %s", async accessLifetime => {
    mocks.grant.mockResolvedValue({ id_token: "id", refresh_token: "refresh", claims: () => ({ sub: "s", exp: now + 300 }), expiresIn: () => accessLifetime });
    const response = await GET(request());
    expect(response.headers.get("location")).toBe("https://app.example/catalog");
    expect(mocks.create).toHaveBeenCalledWith("user", "id", "refresh", new Date((now + 300) * 1000), "demo");
    expect(mocks.grant.mock.calls[0][2]).toEqual({ pkceCodeVerifier: "verifier", expectedState: "state", expectedNonce: "nonce" });
  });
  it.each([undefined, null, "1800000300", NaN, Infinity, 1e20, now, now - 1])("rejects invalid or expired exp %s before DB writes", async exp => {
    mocks.grant.mockResolvedValue({ id_token: "id", claims: () => ({ sub: "s", exp }), expiresIn: () => 3600 });
    expect((await GET(request())).headers.get("location")).toBe("https://app.example/?login_error=failed");
    expect(mocks.query).not.toHaveBeenCalled();
    expect(mocks.create).not.toHaveBeenCalled();
    expect(mocks.clear).toHaveBeenCalled();
  });
});
