import { afterEach, describe, expect, it } from "vite-plus/test";
import {
	consumeReturnTo,
	rememberReturnTo,
	safeReturnPath,
	withNext,
} from "./return-to";

describe("safeReturnPath", () => {
	it.each([
		["/"],
		["/profile"],
		[
			"/auth/cli?challenge=abc&state=x&redirect_uri=http%3A%2F%2F127.0.0.1%3A5000%2Fcallback",
		],
		["/browse/ns/a%2Fb"],
	])("accepts the same-origin path %s", (path) => {
		expect(safeReturnPath(path)).toBe(path);
	});

	it.each([
		["//evil.com"],
		["//evil.com/path"],
		["/\\evil.com"],
		["/x\\y"],
		["https://evil.com"],
		["http://evil.com/"],
		["javascript:alert(1)"],
		["evil.com"],
		["profile"],
		["/\t/evil.com"],
		["/\n/evil.com"],
		[""],
		[null],
		[undefined],
		[42],
	])("rejects %s", (path) => {
		expect(safeReturnPath(path)).toBeNull();
	});
});

describe("withNext", () => {
	it("appends an encoded next for a safe path", () => {
		expect(withNext("/login", "/auth/cli?state=x&challenge=y")).toBe(
			"/login?next=%2Fauth%2Fcli%3Fstate%3Dx%26challenge%3Dy",
		);
	});

	it("drops a root, missing or unsafe path", () => {
		expect(withNext("/login", "/")).toBe("/login");
		expect(withNext("/login", null)).toBe("/login");
		expect(withNext("/login", "//evil.com")).toBe("/login");
	});
});

describe("rememberReturnTo / consumeReturnTo", () => {
	afterEach(() => {
		sessionStorage.clear();
	});

	it("round-trips a safe path once", () => {
		rememberReturnTo("/auth/cli?state=x");
		expect(consumeReturnTo()).toBe("/auth/cli?state=x");
		expect(consumeReturnTo()).toBe("/");
	});

	it("does not store an unsafe path and clears an older one", () => {
		rememberReturnTo("/profile");
		rememberReturnTo("//evil.com");
		expect(consumeReturnTo()).toBe("/");
	});

	it("ignores an unsafe value planted in storage", () => {
		sessionStorage.setItem("elara.returnTo", "https://evil.com");
		expect(consumeReturnTo()).toBe("/");
	});
});
