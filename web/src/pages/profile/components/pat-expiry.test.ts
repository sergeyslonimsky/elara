import { endOfDay } from "date-fns";
import { describe, expect, test } from "vite-plus/test";
import {
	DAY_MS,
	expiryOptions,
	lastAllowedDate,
	resolveExpiry,
} from "./pat-expiry";

const limits = { defaultTtlMs: 30 * DAY_MS, maxTtlMs: 365 * DAY_MS };
const now = new Date(2026, 11, 7, 10, 0, 0).getTime();

describe("expiryOptions", () => {
	test("offers default, presets under the max, the max and a custom date", () => {
		expect(expiryOptions(limits).map((o) => o.label)).toEqual([
			"Default (30 days)",
			"7 days",
			"90 days",
			"Maximum (365 days)",
			"Custom date",
		]);
	});

	test("hides presets longer than the maximum", () => {
		expect(
			expiryOptions({ defaultTtlMs: 7 * DAY_MS, maxTtlMs: 14 * DAY_MS }).map(
				(o) => o.value,
			),
		).toEqual(["default", "max", "custom"]);
	});

	test("falls back to a plain default without limits", () => {
		expect(expiryOptions({}).map((o) => o.label)).toEqual([
			"Default",
			"7 days",
			"30 days",
			"90 days",
			"Custom date",
		]);
	});
});

describe("resolveExpiry", () => {
	test("default sends no expiry", () => {
		expect(resolveExpiry("default", "", limits, now)).toEqual({
			kind: "server-default",
		});
	});

	test.each([
		["7d", 7 * DAY_MS],
		["30d", 30 * DAY_MS],
		["90d", 90 * DAY_MS],
		["max", 365 * DAY_MS],
	] as const)("%s is an exact duration from now", (choice, ms) => {
		expect(resolveExpiry(choice, "", limits, now)).toEqual({
			kind: "at",
			at: new Date(now + ms),
		});
	});

	test("a custom date expires at the end of that local day", () => {
		expect(resolveExpiry("custom", "2027-01-15", limits, now)).toEqual({
			kind: "at",
			at: endOfDay(new Date(2027, 0, 15)),
		});
	});

	test("a custom date on the last allowed day is capped at the maximum", () => {
		const last = lastAllowedDate(limits, now);
		expect(last).toBe("2027-12-07");
		expect(resolveExpiry("custom", last ?? "", limits, now)).toEqual({
			kind: "at",
			at: new Date(now + limits.maxTtlMs),
		});
	});

	test.each([
		["", /pick a date/i],
		["2020-01-01", /in the future/i],
		["2027-12-08", /no later than/i],
	])("rejects custom date %o", (date, reason) => {
		const got = resolveExpiry("custom", date, limits, now);
		expect(got.kind).toBe("invalid");
		expect(got.kind === "invalid" && got.reason).toMatch(reason);
	});
});
