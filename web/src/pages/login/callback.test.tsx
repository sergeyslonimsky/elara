import { useMutation } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import { Route, Routes } from "react-router";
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
import { TestProviders } from "@/test/test-utils";
import { CallbackPage } from "./callback";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useMutation: vi.fn() };
});

interface MutateOptions {
	onSuccess?: () => unknown;
}

const anonymous: AuthContextType = {
	state: { status: "anonymous", authType: AuthType.OIDC },
	logout: vi.fn(),
};

function renderCallback() {
	render(
		<TestProviders
			initialEntries={["/auth/callback?code=c&state=s"]}
			authContext={anonymous}
		>
			<Routes>
				<Route path="/auth/callback" element={<CallbackPage />} />
				<Route path="/auth/cli" element={<div>CLI Page</div>} />
				<Route path="/" element={<div>Dashboard</div>} />
			</Routes>
		</TestProviders>,
	);
}

describe("CallbackPage return-to", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		sessionStorage.clear();
		vi.mocked(useMutation).mockImplementation((() => ({
			mutate: (_input: unknown, opts?: MutateOptions) => {
				void opts?.onSuccess?.();
			},
			isPending: false,
			isError: false,
		})) as unknown as typeof useMutation);
	});

	afterEach(() => {
		sessionStorage.clear();
	});

	it("lands on the stored path after sign-in", async () => {
		sessionStorage.setItem("elara.returnTo", "/auth/cli?state=x");
		renderCallback();
		expect(await screen.findByText("CLI Page")).toBeInTheDocument();
		expect(sessionStorage.getItem("elara.returnTo")).toBeNull();
	});

	it("lands on / when nothing is stored", async () => {
		renderCallback();
		expect(await screen.findByText("Dashboard")).toBeInTheDocument();
	});

	it("lands on / when the stored path is unsafe", async () => {
		sessionStorage.setItem("elara.returnTo", "//evil.com");
		renderCallback();
		expect(await screen.findByText("Dashboard")).toBeInTheDocument();
	});
});
