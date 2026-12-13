import { create } from "@bufbuild/protobuf";
import { useMutation } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { SessionSchema } from "@/gen/elara/session/v1/session_pb";
import { TestProviders } from "@/test/test-utils";
import { TerminateSessionDialog } from "./terminate-session-dialog";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useMutation: vi.fn() };
});

const USER_ID = "00000000-0000-0000-0000-0000000000b2";
const HANDLE = "AAAAAAAAAAAAAAAA";
const mutate = vi.fn();

function renderDialog() {
	render(
		<TestProviders>
			<TerminateSessionDialog
				userId={USER_ID}
				session={create(SessionSchema, { handle: HANDLE })}
			/>
		</TestProviders>,
	);
}

describe("TerminateSessionDialog", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(useMutation).mockReturnValue({
			mutate,
			isPending: false,
		} as unknown as ReturnType<typeof useMutation>);
	});

	test("sends the typed reason", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: "Terminate session" }));
		await ue.type(
			await screen.findByLabelText("Reason (optional)"),
			"  lost laptop ",
		);
		await ue.click(screen.getByRole("button", { name: "Terminate" }));

		expect(mutate).toHaveBeenCalledWith({
			userId: USER_ID,
			handle: HANDLE,
			reason: "lost laptop",
		});
	});

	test("an empty reason leaves the default to the server", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: "Terminate session" }));
		await ue.click(await screen.findByRole("button", { name: "Terminate" }));

		expect(mutate).toHaveBeenCalledWith({
			userId: USER_ID,
			handle: HANDLE,
			reason: "",
		});
	});

	test("cancel terminates nothing", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: "Terminate session" }));
		await ue.click(await screen.findByRole("button", { name: "Cancel" }));

		expect(mutate).not.toHaveBeenCalled();
	});
});
