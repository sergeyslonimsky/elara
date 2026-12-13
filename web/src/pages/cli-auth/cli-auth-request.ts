/**
 * Parsing and redirect building for the `elara auth login` consent page.
 *
 * The CLI opens /auth/cli?challenge=…&state=…&redirect_uri=… and listens on a
 * loopback port for the browser to come back. Everything here is checked
 * before the page offers Approve or Deny: Deny redirects without asking the
 * server, so the redirect target must never be anything but a loopback
 * listener.
 */

const CHALLENGE_RE = /^[A-Za-z0-9_-]{43}$/;
const STATE_RE = /^[A-Za-z0-9_-]{1,128}$/;
const LOOPBACK_HOSTS = ["127.0.0.1", "[::1]", "localhost"];

export interface CLIAuthRequest {
	challenge: string;
	state: string;
	redirectUri: string;
	/** host:port of the CLI listener, shown on the consent screen. */
	redirectHost: string;
}

export type CLIAuthParseResult =
	| { ok: true; request: CLIAuthRequest }
	| { ok: false; error: string };

/**
 * Returns the loopback URL if the value is http://<loopback>:<port>/callback
 * with no credentials, query or fragment, otherwise null.
 */
export function parseLoopbackRedirect(raw: string): URL | null {
	let url: URL;
	try {
		url = new URL(raw);
	} catch {
		return null;
	}
	if (
		url.protocol !== "http:" ||
		!LOOPBACK_HOSTS.includes(url.hostname) ||
		!/^[0-9]+$/.test(url.port) ||
		url.pathname !== "/callback" ||
		url.username !== "" ||
		url.password !== "" ||
		url.search !== "" ||
		url.hash !== ""
	) {
		return null;
	}
	// The parser normalizes ("HTTP://LOCALHOST", "/x/../callback", a bare
	// "?" or "#"); accept only the form the CLI actually sends.
	if (url.href !== raw) {
		return null;
	}
	return url;
}

export function parseCLIAuthRequest(
	params: URLSearchParams,
): CLIAuthParseResult {
	const challenge = params.get("challenge");
	const state = params.get("state");
	const redirectUri = params.get("redirect_uri");

	if (!challenge || !CHALLENGE_RE.test(challenge)) {
		return {
			ok: false,
			error: "The login request has a missing or invalid code challenge.",
		};
	}
	if (!state || !STATE_RE.test(state)) {
		return {
			ok: false,
			error: "The login request has a missing or invalid state.",
		};
	}
	const redirect = redirectUri ? parseLoopbackRedirect(redirectUri) : null;
	if (!redirectUri || !redirect) {
		return {
			ok: false,
			error:
				"The login request has a missing or invalid redirect address. It must be http://127.0.0.1:<port>/callback (or [::1], localhost).",
		};
	}
	return {
		ok: true,
		request: { challenge, state, redirectUri, redirectHost: redirect.host },
	};
}

/** The CLI callback URL carrying the authorization code. */
export function buildApproveRedirect(
	request: Readonly<CLIAuthRequest>,
	code: string,
): string {
	const url = new URL(request.redirectUri);
	url.searchParams.set("code", code);
	url.searchParams.set("state", request.state);
	return url.toString();
}

/** The CLI callback URL reporting that the user denied the request. */
export function buildDenyRedirect(request: Readonly<CLIAuthRequest>): string {
	const url = new URL(request.redirectUri);
	url.searchParams.set("error", "access_denied");
	url.searchParams.set("state", request.state);
	return url.toString();
}

/** Full browser navigation to the CLI listener (a different origin). */
export function leaveTo(url: string): void {
	window.location.assign(url);
}
