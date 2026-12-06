import { create } from "@bufbuild/protobuf";
import { useMutation } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { buildAbility, denyAllAbility } from "@/auth/ability";
import { AuthType } from "@/gen/elara/auth/v1/auth_pb";
import {
	PermissionAction,
	PermissionAssignmentSchema,
	PermissionObject,
} from "@/gen/elara/common/v1/permission_pb";
import { UserSchema } from "@/gen/elara/user/v1/user_pb";
import { authenticatedContext, TestProviders } from "@/test/test-utils";
import { UserDetailHeader } from "./user-detail-header";

// Grants exactly User:Write, matching the backend authorization on
// Deactivate/Reactivate (internal/usecase/user/service_deactivate.go).
const canWriteUserAbility = buildAbility([
	create(PermissionAssignmentSchema, {
		object: PermissionObject.USER,
		action: PermissionAction.WRITE,
		domain: "*",
	}),
]);

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		useMutation: vi.fn(() => ({
			mutate: vi.fn(),
			mutateAsync: vi.fn(),
			isPending: false,
		})),
	};
});

vi.mock("react-router", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		useNavigate: () => vi.fn(),
	};
});

vi.mock("sonner", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		toast: { success: vi.fn(), error: vi.fn() },
	};
});

const regularUser = create(UserSchema, {
	email: "alice@example.com",
	displayName: "Alice",
	isSystem: false,
});

const systemUser = create(UserSchema, {
	email: "system@example.com",
	displayName: "System",
	isSystem: true,
});

describe("UserDetailHeader", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(useMutation).mockReturnValue({
			mutate: vi.fn(),
			mutateAsync: vi.fn(),
			isPending: false,
		} as unknown as ReturnType<typeof useMutation>);
	});

	test("hides actions menu when authType is not BASIC", () => {
		const authContext = authenticatedContext(denyAllAbility, {
			authType: AuthType.NONE,
		});

		render(
			<TestProviders authContext={authContext}>
				<UserDetailHeader user={regularUser} onRefetch={vi.fn()} />
			</TestProviders>,
		);

		expect(
			screen.queryByRole("button", { name: /user actions/i }),
		).not.toBeInTheDocument();
	});

	test("shows Deactivate but not Reset password/Delete in OIDC mode with User:Write", async () => {
		// Regression test: this menu used to be hidden entirely behind
		// isBasicAuth, so an OIDC admin with User:Write could never deactivate
		// a user through the UI even though the backend allowed it.
		const ue = userEvent.setup();
		const authContext = authenticatedContext(canWriteUserAbility, {
			authType: AuthType.OIDC,
		});

		render(
			<TestProviders authContext={authContext}>
				<UserDetailHeader user={regularUser} onRefetch={vi.fn()} />
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: /user actions/i }));

		expect(
			screen.getByRole("menuitem", { name: /deactivate user/i }),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("menuitem", { name: /reset password/i }),
		).not.toBeInTheDocument();
		expect(
			screen.queryByRole("menuitem", { name: /delete user/i }),
		).not.toBeInTheDocument();
	});

	test("hides actions menu in OIDC mode when ability lacks User:Write", () => {
		const authContext = authenticatedContext(denyAllAbility, {
			authType: AuthType.OIDC,
		});

		render(
			<TestProviders authContext={authContext}>
				<UserDetailHeader user={regularUser} onRefetch={vi.fn()} />
			</TestProviders>,
		);

		expect(
			screen.queryByRole("button", { name: /user actions/i }),
		).not.toBeInTheDocument();
	});

	test("hides Deactivate/Reactivate under basic auth when ability lacks User:Write", async () => {
		const ue = userEvent.setup();
		const authContext = authenticatedContext(denyAllAbility, {
			authType: AuthType.BASIC,
		});

		render(
			<TestProviders authContext={authContext}>
				<UserDetailHeader user={regularUser} onRefetch={vi.fn()} />
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: /user actions/i }));

		expect(
			screen.queryByRole("menuitem", { name: /deactivate user/i }),
		).not.toBeInTheDocument();
	});

	test("hides Delete user under basic auth when ability lacks User:Write", async () => {
		// Regression test: Delete was gated only by isBasicAuth, so a read-only
		// basic-auth user saw an enabled "Delete user" action the backend
		// rejects (authorizeUserWrite in service_manage.go).
		const ue = userEvent.setup();
		const authContext = authenticatedContext(denyAllAbility, {
			authType: AuthType.BASIC,
		});

		render(
			<TestProviders authContext={authContext}>
				<UserDetailHeader user={regularUser} onRefetch={vi.fn()} />
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: /user actions/i }));

		expect(
			screen.queryByRole("menuitem", { name: /delete user/i }),
		).not.toBeInTheDocument();
	});

	test("shows Delete user under basic auth with User:Write", async () => {
		const ue = userEvent.setup();
		const authContext = authenticatedContext(canWriteUserAbility, {
			authType: AuthType.BASIC,
		});

		render(
			<TestProviders authContext={authContext}>
				<UserDetailHeader user={regularUser} onRefetch={vi.fn()} />
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: /user actions/i }));

		expect(
			screen.getByRole("menuitem", { name: /delete user/i }),
		).toBeInTheDocument();
	});

	test("shows actions menu when authType is BASIC", () => {
		const authContext = authenticatedContext(denyAllAbility, {
			authType: AuthType.BASIC,
		});

		render(
			<TestProviders authContext={authContext}>
				<UserDetailHeader user={regularUser} onRefetch={vi.fn()} />
			</TestProviders>,
		);

		expect(
			screen.getByRole("button", { name: /user actions/i }),
		).toBeInTheDocument();
	});

	test("system user shows System badge", () => {
		const authContext = authenticatedContext(denyAllAbility, {
			authType: AuthType.BASIC,
		});

		render(
			<TestProviders authContext={authContext}>
				<UserDetailHeader user={systemUser} onRefetch={vi.fn()} />
			</TestProviders>,
		);

		expect(screen.getAllByText("System").length).toBeGreaterThan(0);
	});

	test("clicking Reset password opens dialog", async () => {
		const ue = userEvent.setup();
		const authContext = authenticatedContext(denyAllAbility, {
			authType: AuthType.BASIC,
		});

		render(
			<TestProviders authContext={authContext}>
				<UserDetailHeader user={regularUser} onRefetch={vi.fn()} />
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: /user actions/i }));
		await ue.click(screen.getByRole("menuitem", { name: /reset password/i }));

		expect(
			screen.getByRole("heading", { name: /reset password/i }),
		).toBeInTheDocument();
	});
});
