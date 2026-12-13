/**
 * Return-to handling for the login flow: an unauthenticated visit to a
 * protected page goes through /login and lands back on the same URL.
 *
 * The path travels as a `?next=` query parameter on /login and
 * /change-password. OIDC login leaves the SPA, so the login page also keeps
 * the path in sessionStorage and the /auth/callback page reads it back.
 *
 * Every path is checked by {@link safeReturnPath} on the way in and on the
 * way out, so neither the query string nor storage can turn this into an
 * open redirect.
 */

export const NEXT_PARAM = "next";

const STORAGE_KEY = "elara.returnTo";

/**
 * Returns the path if it is a same-origin relative path ("/x?y"), otherwise
 * null. Rejects protocol-relative ("//host"), backslash ("/\\host") and
 * absolute URLs, and anything that resolves to another origin.
 */
export function safeReturnPath(raw: unknown): string | null {
	if (typeof raw !== "string" || raw.length === 0) {
		return null;
	}
	if (!raw.startsWith("/") || raw.startsWith("//") || raw.includes("\\")) {
		return null;
	}
	// Control characters (tab, newline) are stripped by the URL parser and
	// could otherwise hide a "//" prefix.
	for (const ch of raw) {
		const code = ch.charCodeAt(0);
		if (code < 0x20 || code === 0x7f) {
			return null;
		}
	}
	// A placeholder origin to resolve against; nothing is ever fetched from it.
	const base = "https://elara.invalid";
	let resolved: URL;
	try {
		resolved = new URL(raw, base);
	} catch {
		return null;
	}
	if (resolved.origin !== base) {
		return null;
	}
	return raw;
}

/**
 * Builds `base?next=<path>` when the path is worth returning to, `base`
 * otherwise.
 */
export function withNext(base: string, path: string | null): string {
	const safe = safeReturnPath(path);
	if (!safe || safe === "/") {
		return base;
	}
	return `${base}?${new URLSearchParams({ [NEXT_PARAM]: safe }).toString()}`;
}

/** Stores the path for the OIDC round trip; clears it when it is unsafe. */
export function rememberReturnTo(path: string | null): void {
	try {
		const safe = safeReturnPath(path);
		if (safe) {
			sessionStorage.setItem(STORAGE_KEY, safe);
		} else {
			sessionStorage.removeItem(STORAGE_KEY);
		}
	} catch {
		// Storage unavailable: the user lands on "/" after login.
	}
}

/** Reads and clears the stored path; "/" when none or unsafe. */
export function consumeReturnTo(): string {
	try {
		const stored = sessionStorage.getItem(STORAGE_KEY);
		sessionStorage.removeItem(STORAGE_KEY);
		return safeReturnPath(stored) ?? "/";
	} catch {
		return "/";
	}
}
