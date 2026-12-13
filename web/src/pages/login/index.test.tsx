import { create } from "@bufbuild/protobuf";
import { useMutation } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
	afterEach,
	beforeEach,
	describe,
	expect,
	it,
	vi,
} from "vite-plus/test";
import type { AuthContextType } from "@/components/auth-provider";
import { AuthType } from "@/gen/elara/auth/v1/auth_pb";
import { OIDCLoginResponseSchema } from "@/gen/elara/auth/v1/auth_service_pb";
import { TestProviders } from "@/test/test-utils";
import { LoginPage } from "./index";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useMutation: vi.fn() };
});

const oidcContext: AuthContextType = {
	state: { status: "anonymous", authType: AuthType.OIDC },
	logout: vi.fn(),
};

function renderAt(path: string) {
	render(
		<TestProviders initialEntries={[path]} authContext={oidcContext}>
			<LoginPage />
		</TestProviders>,
	);
}

describe("LoginPage OIDC return-to", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		sessionStorage.clear();
		vi.mocked(useMutation).mockImplementation((() => ({
			// A fragment-only URL keeps jsdom from attempting a real navigation.
			mutateAsync: vi
				.fn()
				.mockResolvedValue(
					create(OIDCLoginResponseSchema, { redirectUrl: "#idp" }),
				),
			isPending: false,
		})) as unknown as typeof useMutation);
	});

	afterEach(() => {
		sessionStorage.clear();
	});

	it("keeps a safe next across the identity provider round trip", async () => {
		const ue = userEvent.setup();
		renderAt(`/login?next=${encodeURIComponent("/auth/cli?state=x")}`);

		await ue.click(
			screen.getByRole("button", {
				name: /sign in with your identity provider/i,
			}),
		);

		expect(sessionStorage.getItem("elara.returnTo")).toBe("/auth/cli?state=x");
	});

	it("does not keep an unsafe next", async () => {
		const ue = userEvent.setup();
		renderAt(`/login?next=${encodeURIComponent("//evil.com")}`);

		await ue.click(
			screen.getByRole("button", {
				name: /sign in with your identity provider/i,
			}),
		);

		expect(sessionStorage.getItem("elara.returnTo")).toBeNull();
	});
});
