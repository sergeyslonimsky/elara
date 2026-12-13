import { create } from "@bufbuild/protobuf";
import { useMutation } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { RevokeMyOtherSessionsResponseSchema } from "@/gen/elara/session/v1/session_service_pb";
import { invalidateAllSessions } from "@/lib/queries";
import { TestProviders } from "@/test/test-utils";
import { LogoutOthersDialog } from "./logout-others-dialog";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useMutation: vi.fn() };
});

vi.mock("@/lib/queries", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, invalidateAllSessions: vi.fn() };
});

const mutate = vi.fn();

interface MutationOptions {
	onSuccess?: (res: unknown) => unknown;
}

describe("LogoutOthersDialog", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(useMutation).mockImplementation(((
			_method: unknown,
			opts?: MutationOptions,
		) => ({
			mutate: (input: unknown) => {
				mutate(input);
				opts?.onSuccess?.(
					create(RevokeMyOtherSessionsResponseSchema, { revokedCount: 3 }),
				);
			},
			isPending: false,
		})) as unknown as typeof useMutation);
	});

	test("confirms, revokes the others and reports the count", async () => {
		const ue = userEvent.setup();
		render(
			<TestProviders>
				<LogoutOthersDialog />
			</TestProviders>,
		);

		await ue.click(
			screen.getByRole("button", { name: "Log out everywhere else" }),
		);
		expect(await screen.findByRole("alertdialog")).toHaveTextContent(
			/this session stays signed in/i,
		);
		expect(mutate).not.toHaveBeenCalled();

		await ue.click(screen.getByRole("button", { name: "Log out others" }));

		expect(mutate).toHaveBeenCalledWith({});
		expect(invalidateAllSessions).toHaveBeenCalled();
		expect(
			await screen.findByText("Signed out of 3 other sessions"),
		).toBeInTheDocument();
	});

	test("cancel revokes nothing", async () => {
		const ue = userEvent.setup();
		render(
			<TestProviders>
				<LogoutOthersDialog />
			</TestProviders>,
		);

		await ue.click(
			screen.getByRole("button", { name: "Log out everywhere else" }),
		);
		await ue.click(await screen.findByRole("button", { name: "Cancel" }));

		expect(mutate).not.toHaveBeenCalled();
	});
});
