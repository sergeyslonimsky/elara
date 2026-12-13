import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { type AppAbility, buildAbility, denyAllAbility } from "@/auth/ability";
import {
	PermissionAction,
	PermissionAssignmentSchema,
	PermissionObject,
} from "@/gen/elara/common/v1/permission_pb";
import { listUserSessions } from "@/gen/elara/session/v1/session_service-SessionService_connectquery";
import { UserSchema } from "@/gen/elara/user/v1/user_pb";
import { authenticatedContext, TestProviders } from "@/test/test-utils";
import { UserDetailTabs } from "./user-detail-tabs";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		useQuery: vi.fn(),
		useMutation: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
	};
});

const USER_ID = "00000000-0000-0000-0000-0000000000b2";

function ability(action: PermissionAction): AppAbility {
	return buildAbility([
		create(PermissionAssignmentSchema, {
			object: PermissionObject.USER,
			action,
			domain: "*",
		}),
	]);
}

function renderTabs(a: AppAbility) {
	render(
		<TestProviders authContext={authenticatedContext(a)}>
			<UserDetailTabs
				user={create(UserSchema, { id: USER_ID, email: "bob@example.com" })}
				visibleGroupIds={[]}
				membershipVersion={0n}
			/>
		</TestProviders>,
	);
}

describe("UserDetailTabs", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(useQuery).mockReturnValue({
			data: undefined,
			isLoading: false,
			error: null,
		} as unknown as ReturnType<typeof useQuery>);
	});

	test("offers the sessions tab to whoever may manage users", async () => {
		const ue = userEvent.setup();
		renderTabs(ability(PermissionAction.WRITE));

		await ue.click(screen.getByRole("tab", { name: "Sessions" }));

		expect(
			await screen.findByRole("heading", { name: "Sessions" }),
		).toBeInTheDocument();
		expect(vi.mocked(useQuery)).toHaveBeenCalledWith(
			listUserSessions,
			{ userId: USER_ID },
			expect.anything(),
		);
	});

	test("hides the sessions tab from read-only callers", () => {
		renderTabs(ability(PermissionAction.READ));

		expect(screen.getByRole("tab", { name: "Profile" })).toBeInTheDocument();
		expect(
			screen.queryByRole("tab", { name: "Sessions" }),
		).not.toBeInTheDocument();
	});

	test("hides the sessions tab without any user rights", () => {
		renderTabs(denyAllAbility);

		expect(
			screen.queryByRole("tab", { name: "Sessions" }),
		).not.toBeInTheDocument();
		expect(vi.mocked(useQuery)).not.toHaveBeenCalledWith(
			listUserSessions,
			expect.anything(),
			expect.anything(),
		);
	});
});
