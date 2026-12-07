import type { Duration } from "@bufbuild/protobuf/wkt";
import { useAuth } from "@/components/auth-provider";

export interface PATSettings {
	/** Whether PATService is available; the server's own mount rule. */
	readonly enabled: boolean;
	/** Expiry the server applies when a request sends none, in ms. */
	readonly defaultTtlMs?: number;
	/** Longest expiry the server accepts, in ms. */
	readonly maxTtlMs?: number;
}

const DISABLED: PATSettings = { enabled: false };

export function durationToMs(d: Duration | undefined): number | undefined {
	if (!d) return undefined;
	const ms = Number(d.seconds) * 1000 + Math.floor(d.nanos / 1_000_000);
	return ms > 0 ? ms : undefined;
}

/**
 * Personal access token settings from the server's capabilities. Fails closed
 * (disabled) until the caller is authenticated.
 */
export function usePATSettings(): PATSettings {
	const { state } = useAuth();
	if (state.status !== "authenticated" || !state.capabilities.patsEnabled) {
		return DISABLED;
	}
	return {
		enabled: true,
		defaultTtlMs: durationToMs(state.capabilities.patDefaultTtl),
		maxTtlMs: durationToMs(state.capabilities.patMaxTtl),
	};
}

/** Whether the personal access token UI should be shown for the caller. */
export function usePATsEnabled(): boolean {
	return usePATSettings().enabled;
}
