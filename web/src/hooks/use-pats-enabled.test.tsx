import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { DurationSchema } from "@bufbuild/protobuf/wkt";
import { renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, test } from "vite-plus/test";
import { denyAllAbility } from "@/auth/ability";
import type { AuthContextType } from "@/components/auth-provider";
import { AuthType } from "@/gen/elara/auth/v1/auth_pb";
import type { GetCapabilitiesResponseSchema } from "@/gen/elara/capabilities/v1/capabilities_service_pb";
import { authenticatedContext, TestProviders } from "@/test/test-utils";
import {
	durationToMs,
	usePATSettings,
	usePATsEnabled,
} from "./use-pats-enabled";

const DAY_S = 86_400n;

function wrapperFor(authContext: AuthContextType) {
	return ({ children }: { children: ReactNode }) => (
		<TestProviders authContext={authContext}>{children}</TestProviders>
	);
}

function withCapabilities(
	capabilities: MessageInitShape<typeof GetCapabilitiesResponseSchema>,
) {
	return wrapperFor(
		authenticatedContext(denyAllAbility, {
			authType: AuthType.BASIC,
			capabilities,
		}),
	);
}

describe("durationToMs", () => {
	test.each([
		[undefined, undefined],
		[create(DurationSchema, { seconds: 0n }), undefined],
		[create(DurationSchema, { seconds: 2n, nanos: 500_000_000 }), 2500],
	])("%o → %o", (d, want) => {
		expect(durationToMs(d)).toBe(want);
	});
});

describe("usePATSettings", () => {
	test("follows the server's patsEnabled flag", () => {
		const { result } = renderHook(() => usePATSettings(), {
			wrapper: withCapabilities({
				patsEnabled: true,
				patDefaultTtl: { seconds: 30n * DAY_S },
				patMaxTtl: { seconds: 365n * DAY_S },
			}),
		});

		expect(result.current).toEqual({
			enabled: true,
			defaultTtlMs: 30 * 86_400_000,
			maxTtlMs: 365 * 86_400_000,
		});
	});

	test("is disabled when the server says so, whatever the other flags", () => {
		const { result } = renderHook(() => usePATsEnabled(), {
			wrapper: withCapabilities({
				patsEnabled: false,
				etcdTokenAuthEnabled: true,
				userManagementEnabled: true,
			}),
		});

		expect(result.current).toBe(false);
	});

	test("is disabled while not authenticated", () => {
		const { result } = renderHook(() => usePATsEnabled(), {
			wrapper: wrapperFor({
				state: { status: "loading" },
				logout: async () => {},
			}),
		});

		expect(result.current).toBe(false);
	});
});
