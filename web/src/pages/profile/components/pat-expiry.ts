import { endOfDay, format, parseISO, startOfDay } from "date-fns";

export const DAY_MS = 86_400_000;

export const EXPIRY_CHOICES = [
	"default",
	"7d",
	"30d",
	"90d",
	"max",
	"custom",
] as const;

export type ExpiryChoice = (typeof EXPIRY_CHOICES)[number];

export interface ExpiryLimits {
	/** Expiry the server applies when a request sends none, in ms. */
	readonly defaultTtlMs?: number;
	/** Longest expiry the server accepts, in ms. */
	readonly maxTtlMs?: number;
}

export interface ExpiryOption {
	readonly value: ExpiryChoice;
	readonly label: string;
}

export type ResolvedExpiry =
	| { readonly kind: "server-default" }
	| { readonly kind: "at"; readonly at: Date }
	| { readonly kind: "invalid"; readonly reason: string };

const FIXED_PRESETS = [
	{ value: "7d", days: 7 },
	{ value: "30d", days: 30 },
	{ value: "90d", days: 90 },
] as const satisfies readonly { value: ExpiryChoice; days: number }[];

export function isExpiryChoice(value: unknown): value is ExpiryChoice {
	return (
		typeof value === "string" &&
		(EXPIRY_CHOICES as readonly string[]).includes(value)
	);
}

export function formatDays(ms: number): string {
	const days = Math.round(ms / DAY_MS);
	return `${days} day${days === 1 ? "" : "s"}`;
}

/**
 * The expiry choices to offer: the server default first, fixed presets that
 * fit under the maximum (and don't duplicate the default or maximum), the
 * maximum itself, and a custom date.
 */
export function expiryOptions(limits: ExpiryLimits): ExpiryOption[] {
	const { defaultTtlMs, maxTtlMs } = limits;
	const options: ExpiryOption[] = [
		{
			value: "default",
			label: defaultTtlMs ? `Default (${formatDays(defaultTtlMs)})` : "Default",
		},
	];
	for (const preset of FIXED_PRESETS) {
		const ms = preset.days * DAY_MS;
		if (maxTtlMs !== undefined && ms > maxTtlMs) continue;
		if (ms === defaultTtlMs || ms === maxTtlMs) continue;
		options.push({ value: preset.value, label: formatDays(ms) });
	}
	if (maxTtlMs !== undefined && maxTtlMs !== defaultTtlMs) {
		options.push({ value: "max", label: `Maximum (${formatDays(maxTtlMs)})` });
	}
	options.push({ value: "custom", label: "Custom date" });
	return options;
}

/** The last calendar day a custom expiry may fall on, as yyyy-MM-dd. */
export function lastAllowedDate(
	limits: ExpiryLimits,
	nowMs: number,
): string | undefined {
	if (limits.maxTtlMs === undefined) return undefined;
	return format(nowMs + limits.maxTtlMs, "yyyy-MM-dd");
}

/**
 * Resolves a choice to what the request carries. "default" sends no expiry
 * so the server default applies. Presets are exact durations from now (not
 * calendar days, which DST would stretch or shrink by an hour). A custom date
 * expires at the end of that local day, capped at now + maximum.
 */
export function resolveExpiry(
	choice: ExpiryChoice,
	customDate: string,
	limits: ExpiryLimits,
	nowMs: number,
): ResolvedExpiry {
	const fixed = FIXED_PRESETS.find((p) => p.value === choice);
	if (fixed) return { kind: "at", at: new Date(nowMs + fixed.days * DAY_MS) };

	switch (choice) {
		case "default":
			return { kind: "server-default" };
		case "max":
			return limits.maxTtlMs === undefined
				? { kind: "invalid", reason: "The maximum expiry is unknown" }
				: { kind: "at", at: new Date(nowMs + limits.maxTtlMs) };
		default:
			return resolveCustom(customDate, limits, nowMs);
	}
}

function resolveCustom(
	customDate: string,
	limits: ExpiryLimits,
	nowMs: number,
): ResolvedExpiry {
	const date = customDate ? parseISO(customDate) : null;
	if (!date || Number.isNaN(date.getTime())) {
		return { kind: "invalid", reason: "Pick a date" };
	}
	const end = endOfDay(date).getTime();
	if (end <= nowMs) {
		return { kind: "invalid", reason: "Pick a date in the future" };
	}
	if (limits.maxTtlMs === undefined) return { kind: "at", at: new Date(end) };

	const limit = nowMs + limits.maxTtlMs;
	if (startOfDay(date).getTime() > limit) {
		return {
			kind: "invalid",
			reason: `Pick a date no later than ${format(limit, "PP")}`,
		};
	}
	return { kind: "at", at: new Date(Math.min(end, limit)) };
}
