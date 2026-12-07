import { create } from "@bufbuild/protobuf";
import { renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, test } from "vite-plus/test";
import { denyAllAbility } from "@/auth/ability";
import { AuthType } from "@/gen/elara/auth/v1/auth_pb";
import { GetCapabilitiesResponseSchema } from "@/gen/elara/capabilities/v1/capabilities_service_pb";
import { authenticatedContext, TestProviders } from "@/test/test-utils";
import { patsEnabled, usePATsEnabled } from "./use-pats-enabled";

const both = create(GetCapabilitiesResponseSchema, {
	etcdTokenAuthEnabled: true,
	userManagementEnabled: true,
});

describe("patsEnabled", () => {
	test.each([
		["both auths on, basic", both, AuthType.BASIC, true],
		["both auths on, oidc", both, AuthType.OIDC, true],
		["passthrough auth", both, AuthType.NONE, false],
		["auth type unknown", both, undefined, false],
		[
			"etcd client auth off",
			create(GetCapabilitiesResponseSchema, { userManagementEnabled: true }),
			AuthType.BASIC,
			false,
		],
		[
			"ui auth off",
			create(GetCapabilitiesResponseSchema, { etcdTokenAuthEnabled: true }),
			AuthType.BASIC,
			false,
		],
	])("%s", (_name, capabilities, authType, want) => {
		expect(patsEnabled(capabilities, authType)).toBe(want);
	});
});

describe("usePATsEnabled", () => {
	test("reads capabilities from the auth context", () => {
		const authContext = authenticatedContext(denyAllAbility, {
			authType: AuthType.BASIC,
		});
		const { result } = renderHook(() => usePATsEnabled(), {
			wrapper: ({ children }: { children: ReactNode }) => (
				<TestProviders authContext={authContext}>{children}</TestProviders>
			),
		});

		expect(result.current).toBe(true);
	});

	test("is false while not authenticated", () => {
		const { result } = renderHook(() => usePATsEnabled(), {
			wrapper: ({ children }: { children: ReactNode }) => (
				<TestProviders
					authContext={{ state: { status: "loading" }, logout: async () => {} }}
				>
					{children}
				</TestProviders>
			),
		});

		expect(result.current).toBe(false);
	});
});
