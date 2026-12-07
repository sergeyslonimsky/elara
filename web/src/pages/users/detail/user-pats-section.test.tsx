import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { useQuery } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { denyAllAbility } from "@/auth/ability";
import { AuthType } from "@/gen/elara/auth/v1/auth_pb";
import {
	PersonalAccessTokenSchema,
	ScopeSchema,
} from "@/gen/elara/pat/v1/pat_pb";
import { authenticatedContext, TestProviders } from "@/test/test-utils";
import { UserPATsSection } from "./user-pats-section";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		useQuery: vi.fn(),
		useMutation: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
	};
});

const USER_ID = "00000000-0000-0000-0000-0000000000b2";

function mockList(state: { data?: unknown; error?: unknown }) {
	vi.mocked(useQuery).mockReturnValue({
		data: state.data,
		isLoading: false,
		error: state.error ?? null,
		isFetching: false,
	} as unknown as ReturnType<typeof useQuery>);
}

function renderSection(capabilities?: { etcdTokenAuthEnabled?: boolean }) {
	render(
		<TestProviders
			authContext={authenticatedContext(denyAllAbility, {
				authType: AuthType.BASIC,
				capabilities,
			})}
		>
			<UserPATsSection userId={USER_ID} />
		</TestProviders>,
	);
}

const heading = { name: "Personal access tokens" } as const;

describe("UserPATsSection", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	test("lists the user's PATs with revoke but no generate", () => {
		mockList({
			data: {
				pats: [
					create(PersonalAccessTokenSchema, {
						id: "pat-1",
						name: "laptop",
						scope: create(ScopeSchema, { readOnly: true }),
					}),
				],
			},
		});
		renderSection();

		expect(screen.getByRole("heading", heading)).toBeInTheDocument();
		expect(screen.getByText("laptop")).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Revoke laptop" }),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: /generate/i }),
		).not.toBeInTheDocument();
		expect(vi.mocked(useQuery)).toHaveBeenCalledWith(
			expect.anything(),
			{ userId: USER_ID },
			expect.objectContaining({ enabled: true }),
		);
	});

	test("is hidden when the caller may not see the user's PATs", () => {
		mockList({
			error: new ConnectError("denied", Code.PermissionDenied),
		});
		renderSection();

		expect(screen.queryByRole("heading", heading)).not.toBeInTheDocument();
		expect(screen.queryByText(/denied/)).not.toBeInTheDocument();
	});

	test("shows other errors", () => {
		mockList({ error: new ConnectError("boom", Code.Internal) });
		renderSection();

		expect(screen.getByRole("heading", heading)).toBeInTheDocument();
		expect(screen.getByText(/boom/)).toBeInTheDocument();
	});

	test("is hidden and does not query when PATs are off", () => {
		mockList({ data: { pats: [] } });
		renderSection({ etcdTokenAuthEnabled: false });

		expect(screen.queryByRole("heading", heading)).not.toBeInTheDocument();
		expect(vi.mocked(useQuery)).toHaveBeenCalledWith(
			expect.anything(),
			{ userId: USER_ID },
			expect.objectContaining({ enabled: false }),
		);
	});
});
