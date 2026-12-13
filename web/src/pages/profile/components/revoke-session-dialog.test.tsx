import { create } from "@bufbuild/protobuf";
import { useMutation } from "@connectrpc/connect-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { denyAllAbility } from "@/auth/ability";
import { SessionSchema } from "@/gen/elara/session/v1/session_pb";
import { invalidateAllSessions } from "@/lib/queries";
import { authenticatedContext, TestProviders } from "@/test/test-utils";
import { RevokeSessionDialog } from "./revoke-session-dialog";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useMutation: vi.fn() };
});

vi.mock("@/lib/queries", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, invalidateAllSessions: vi.fn() };
});

const mockNavigate = vi.fn();
vi.mock("react-router", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useNavigate: () => mockNavigate };
});

const mutate = vi.fn();

interface MutationOptions {
	onSuccess?: () => unknown;
}

function renderDialog(current: boolean, logout = vi.fn(async () => {})) {
	render(
		<TestProviders
			authContext={authenticatedContext(denyAllAbility, { logout })}
		>
			<RevokeSessionDialog
				session={create(SessionSchema, { handle: "AAAAAAAAAAAAAAAA", current })}
			/>
		</TestProviders>,
	);
	return logout;
}

describe("RevokeSessionDialog", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(useMutation).mockImplementation(((
			_method: unknown,
			opts?: MutationOptions,
		) => ({
			mutate: (input: unknown) => {
				mutate(input);
				void opts?.onSuccess?.();
			},
			isPending: false,
		})) as unknown as typeof useMutation);
	});

	test("revoking another session asks first and does not log out", async () => {
		const ue = userEvent.setup();
		const logout = renderDialog(false);

		await ue.click(screen.getByRole("button", { name: "Revoke session" }));
		expect(await screen.findByRole("alertdialog")).toHaveTextContent(
			/signed out immediately/i,
		);
		expect(mutate).not.toHaveBeenCalled();

		await ue.click(screen.getByRole("button", { name: "Revoke" }));

		expect(mutate).toHaveBeenCalledWith({ handle: "AAAAAAAAAAAAAAAA" });
		expect(invalidateAllSessions).toHaveBeenCalled();
		expect(logout).not.toHaveBeenCalled();
		expect(mockNavigate).not.toHaveBeenCalled();
	});

	test("revoking the current session logs out and goes to login", async () => {
		const ue = userEvent.setup();
		const logout = renderDialog(true);

		await ue.click(
			screen.getByRole("button", { name: "Sign out this session" }),
		);
		expect(await screen.findByRole("alertdialog")).toHaveTextContent(
			/signs you out/i,
		);
		await ue.click(screen.getByRole("button", { name: "Revoke" }));

		expect(mutate).toHaveBeenCalledWith({ handle: "AAAAAAAAAAAAAAAA" });
		await waitFor(() => expect(logout).toHaveBeenCalled());
		await waitFor(() =>
			expect(mockNavigate).toHaveBeenCalledWith("/login", { replace: true }),
		);
	});

	test("still goes to login when the logout RPC fails", async () => {
		const ue = userEvent.setup();
		renderDialog(
			true,
			vi.fn(async () => {
				throw new Error("unauthenticated");
			}),
		);

		await ue.click(
			screen.getByRole("button", { name: "Sign out this session" }),
		);
		await ue.click(await screen.findByRole("button", { name: "Revoke" }));

		await waitFor(() =>
			expect(mockNavigate).toHaveBeenCalledWith("/login", { replace: true }),
		);
	});
});
