import { useMutation } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import {
	revokeMyPAT,
	revokeUserPAT,
} from "@/gen/elara/pat/v1/pat_service-PATService_connectquery";
import { invalidateAllPATs } from "@/lib/queries";
import { TestProviders } from "@/test/test-utils";
import { RevokePATDialog } from "./revoke-pat-dialog";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useMutation: vi.fn() };
});

vi.mock("@/lib/queries", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, invalidateAllPATs: vi.fn() };
});

const PAT_ID = "00000000-0000-0000-0000-0000000000a1";
const USER_ID = "00000000-0000-0000-0000-0000000000b2";

const revokeMine = vi.fn();
const revokeUsers = vi.fn();

describe("RevokePATDialog", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(useMutation).mockImplementation(((method: unknown) => ({
			mutate: method === revokeMyPAT ? revokeMine : revokeUsers,
			isPending: false,
		})) as unknown as typeof useMutation);
	});

	test("asks for confirmation before revoking the caller's own PAT", async () => {
		const ue = userEvent.setup();
		render(
			<TestProviders>
				<RevokePATDialog patId={PAT_ID} patName="laptop" />
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: "Revoke laptop" }));
		const dialog = await screen.findByRole("alertdialog");
		expect(dialog).toHaveTextContent(/will stop working/i);
		expect(revokeMine).not.toHaveBeenCalled();

		await ue.click(screen.getByRole("button", { name: "Revoke" }));

		expect(revokeMine).toHaveBeenCalledWith({ id: PAT_ID });
		expect(revokeUsers).not.toHaveBeenCalled();
	});

	test("cancel leaves the PAT alone", async () => {
		const ue = userEvent.setup();
		render(
			<TestProviders>
				<RevokePATDialog patId={PAT_ID} patName="laptop" />
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: "Revoke laptop" }));
		await ue.click(await screen.findByRole("button", { name: "Cancel" }));

		expect(revokeMine).not.toHaveBeenCalled();
	});

	test("revokes another user's PAT through the admin RPC", async () => {
		const ue = userEvent.setup();
		render(
			<TestProviders>
				<RevokePATDialog patId={PAT_ID} patName="laptop" userId={USER_ID} />
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: "Revoke laptop" }));
		await ue.click(await screen.findByRole("button", { name: "Revoke" }));

		expect(revokeUsers).toHaveBeenCalledWith({ userId: USER_ID, id: PAT_ID });
		expect(revokeMine).not.toHaveBeenCalled();
		expect(vi.mocked(useMutation)).toHaveBeenCalledWith(
			revokeUserPAT,
			expect.anything(),
		);
	});

	test("refreshes both the own and the admin PAT lists after a revoke", async () => {
		const ue = userEvent.setup();
		vi.mocked(useMutation).mockImplementation(((
			_method: unknown,
			opts: { onSuccess?: () => void },
		) => ({
			mutate: vi.fn(() => opts.onSuccess?.()),
			isPending: false,
		})) as unknown as typeof useMutation);
		render(
			<TestProviders>
				<RevokePATDialog patId={PAT_ID} patName="laptop" userId={USER_ID} />
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: "Revoke laptop" }));
		await ue.click(await screen.findByRole("button", { name: "Revoke" }));

		expect(invalidateAllPATs).toHaveBeenCalledOnce();
	});
});
