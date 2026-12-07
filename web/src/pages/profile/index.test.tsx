import { useQuery } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { denyAllAbility } from "@/auth/ability";
import { AuthType } from "@/gen/elara/auth/v1/auth_pb";
import { authenticatedContext, TestProviders } from "@/test/test-utils";
import { ProfilePage } from "./index";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		useQuery: vi.fn(),
		useMutation: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
	};
});

function renderPage(
	capabilities: {
		etcdTokenAuthEnabled?: boolean;
		userManagementEnabled?: boolean;
	},
	authType: AuthType = AuthType.BASIC,
) {
	render(
		<TestProviders
			authContext={authenticatedContext(denyAllAbility, {
				authType,
				user: { email: "alice@example.com", name: "Alice" },
				capabilities,
			})}
		>
			<ProfilePage />
		</TestProviders>,
	);
}

const patsHeading = { name: "Personal access tokens" } as const;

describe("ProfilePage", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(useQuery).mockReturnValue({
			data: { pats: [] },
			isLoading: false,
			error: null,
			isFetching: false,
		} as unknown as ReturnType<typeof useQuery>);
	});

	test("shows the account and the PAT section when both auths are on", () => {
		renderPage({ etcdTokenAuthEnabled: true, userManagementEnabled: true });

		expect(screen.getByText("alice@example.com")).toBeInTheDocument();
		expect(screen.getByText("Alice")).toBeInTheDocument();
		expect(screen.getByRole("heading", patsHeading)).toBeInTheDocument();
	});

	test.each([
		["etcd client auth is off", { etcdTokenAuthEnabled: false }],
		["UI auth is off", { userManagementEnabled: false }],
	])("hides the PAT section when %s", (_name, capabilities) => {
		renderPage(capabilities);

		expect(screen.getByText("alice@example.com")).toBeInTheDocument();
		expect(screen.queryByRole("heading", patsHeading)).not.toBeInTheDocument();
	});

	test("hides the PAT section under passthrough auth", () => {
		renderPage(
			{ etcdTokenAuthEnabled: true, userManagementEnabled: true },
			AuthType.NONE,
		);

		expect(screen.queryByRole("heading", patsHeading)).not.toBeInTheDocument();
	});
});
