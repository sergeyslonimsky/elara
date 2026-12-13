import { describe, expect, it } from "vite-plus/test";
import {
	buildApproveRedirect,
	buildDenyRedirect,
	parseCLIAuthRequest,
	parseLoopbackRedirect,
} from "./cli-auth-request";

const CHALLENGE = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM";

function params(overrides: Record<string, string | null> = {}) {
	const values: Record<string, string | null> = {
		challenge: CHALLENGE,
		state: "st4te_-",
		redirect_uri: "http://127.0.0.1:53111/callback",
		...overrides,
	};
	const p = new URLSearchParams();
	for (const [k, v] of Object.entries(values)) {
		if (v !== null) {
			p.set(k, v);
		}
	}
	return p;
}

describe("parseLoopbackRedirect", () => {
	it.each([
		["http://127.0.0.1:53111/callback"],
		["http://[::1]:53111/callback"],
		["http://localhost:1/callback"],
	])("accepts %s", (uri) => {
		expect(parseLoopbackRedirect(uri)).not.toBeNull();
	});

	it.each([
		["https://127.0.0.1:53111/callback"],
		["https://evil.com/callback"],
		["http://evil.com:53111/callback"],
		["http://127.0.0.2:53111/callback"],
		["http://localhost.evil.com:53111/callback"],
		["http://127.0.0.1/callback"],
		["http://127.0.0.1:53111/"],
		["http://127.0.0.1:53111/callback/"],
		["http://127.0.0.1:53111/x/../callback"],
		["http://user:pw@127.0.0.1:53111/callback"],
		["http://127.0.0.1:53111/callback?x=1"],
		["http://127.0.0.1:53111/callback#frag"],
		["HTTP://LOCALHOST:53111/callback"],
		["/callback"],
		["not a url"],
	])("rejects %s", (uri) => {
		expect(parseLoopbackRedirect(uri)).toBeNull();
	});
});

describe("parseCLIAuthRequest", () => {
	it("returns the request for valid params", () => {
		const result = parseCLIAuthRequest(params());
		expect(result).toEqual({
			ok: true,
			request: {
				challenge: CHALLENGE,
				state: "st4te_-",
				redirectUri: "http://127.0.0.1:53111/callback",
				redirectHost: "127.0.0.1:53111",
			},
		});
	});

	it.each([
		["missing challenge", { challenge: null }],
		["short challenge", { challenge: CHALLENGE.slice(1) }],
		["challenge with padding", { challenge: `${CHALLENGE.slice(1)}=` }],
		["missing state", { state: null }],
		["empty state", { state: "" }],
		["state with bad characters", { state: "a b" }],
		["state too long", { state: "a".repeat(129) }],
		["missing redirect", { redirect_uri: null }],
		["remote redirect", { redirect_uri: "https://evil.com/callback" }],
	])("rejects %s", (_name, overrides) => {
		expect(parseCLIAuthRequest(params(overrides)).ok).toBe(false);
	});
});

describe("redirect builders", () => {
	const result = parseCLIAuthRequest(params());
	if (!result.ok) {
		throw new Error("fixture must parse");
	}
	const request = result.request;

	it("puts code and state on the approve redirect", () => {
		expect(buildApproveRedirect(request, "c0de")).toBe(
			"http://127.0.0.1:53111/callback?code=c0de&state=st4te_-",
		);
	});

	it("puts access_denied and state on the deny redirect", () => {
		expect(buildDenyRedirect(request)).toBe(
			"http://127.0.0.1:53111/callback?error=access_denied&state=st4te_-",
		);
	});
});
