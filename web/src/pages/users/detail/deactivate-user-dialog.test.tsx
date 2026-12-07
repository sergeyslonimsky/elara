import { create } from "@bufbuild/protobuf";
import { useMutation } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { UserSchema } from "@/gen/elara/user/v1/user_pb";
import { invalidateUserPATs } from "@/lib/queries";
import { TestProviders } from "@/test/test-utils";
import { DeactivateUserDialog } from "./deactivate-user-dialog";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useMutation: vi.fn() };
});

vi.mock("@/lib/queries", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, invalidate: vi.fn(), invalidateUserPATs: vi.fn() };
});

const mockUser = create(UserSchema, {
	id: "00000000-0000-0000-0000-00000000000a",
	email: "alice@example.com",
});

describe("DeactivateUserDialog", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(useMutation).mockImplementation(((
			_method: unknown,
			opts: { onSuccess?: () => void },
		) => ({
			mutate: vi.fn(() => opts.onSuccess?.()),
			isPending: false,
		})) as unknown as typeof useMutation);
	});

	test("refreshes the user's PAT list after success", async () => {
		const ue = userEvent.setup();
		const onSuccess = vi.fn();
		render(
			<TestProviders>
				<DeactivateUserDialog
					user={mockUser}
					open
					onOpenChange={vi.fn()}
					onSuccess={onSuccess}
				/>
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: "Deactivate user" }));

		expect(onSuccess).toHaveBeenCalledOnce();
		expect(invalidateUserPATs).toHaveBeenCalledWith(
			expect.anything(),
			mockUser.id,
		);
	});
});
