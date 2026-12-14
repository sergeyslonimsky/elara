import { create } from "@bufbuild/protobuf";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { format } from "date-fns";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { NamespaceSchema } from "@/gen/elara/namespace/v1/namespace_pb";
import { TokenSchema } from "@/gen/elara/token/v1/token_pb";
import {
	type CreateTokenRequest,
	CreateTokenResponseSchema,
} from "@/gen/elara/token/v1/token_service_pb";
import { TestProviders } from "@/test/test-utils";
import { CreateTokenDialog, DEFAULT_EXPIRY_TIME } from "./create-token-dialog";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		useQuery: vi.fn(),
		useMutation: vi.fn(),
	};
});

const response = create(CreateTokenResponseSchema, {
	token: create(TokenSchema, {
		id: "tok-1",
		name: "billing-ci",
		username: "billing-ci-k7x2pq",
	}),
	rawToken: "elara_secret_value",
});

type MutationOptions = {
	onSuccess?: (
		data: typeof response,
		vars: Partial<CreateTokenRequest>,
	) => void;
};

const mutate = vi.fn<(vars: Partial<CreateTokenRequest>) => void>();

function renderDialog() {
	render(
		<TestProviders>
			<CreateTokenDialog />
		</TestProviders>,
	);
}

async function fillRequired(ue: ReturnType<typeof userEvent.setup>) {
	await ue.click(screen.getByRole("button", { name: /new token/i }));
	await ue.type(screen.getByLabelText("Name prefix"), "billing-ci");
	await ue.click(screen.getByRole("button", { name: /namespaces/i }));
	await ue.click(screen.getByRole("button", { name: "production" }));
	await ue.keyboard("{Escape}");
}

/** The expiry the CreateToken request carried, as a Date. */
function sentExpiry(): Date | undefined {
	const call = mutate.mock.calls[0];
	if (!call) throw new Error("CreateToken was not called");
	const { expiresAt } = call[0];
	return expiresAt ? timestampDate(expiresAt) : undefined;
}

const today = () => new Date();

const todayButton = () =>
	screen.findByRole("button", {
		name: new RegExp(format(today(), "PPPP")),
	});

describe("CreateTokenDialog", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(useQuery).mockReturnValue({
			data: {
				namespaces: [create(NamespaceSchema, { name: "production" })],
				pagination: { total: 1 },
			},
			isFetching: false,
		} as unknown as ReturnType<typeof useQuery>);
		vi.mocked(useMutation).mockImplementation(((
			_method: unknown,
			opts: MutationOptions,
		) => ({
			mutate: (vars: Partial<CreateTokenRequest>) => {
				mutate(vars);
				opts.onSuccess?.(response, vars);
			},
			isPending: false,
		})) as unknown as typeof useMutation);
	});

	test("labels the name field as a prefix with help text", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /new token/i }));

		const input = screen.getByLabelText("Name prefix");
		expect(input).toHaveAccessibleDescription(
			/server appends a random suffix/i,
		);
	});

	test.each([
		["Billing", /lowercase letters, digits/i],
		["ci:prod", /lowercase letters, digits/i],
		["-ci", /starting and ending with a letter or digit/i],
		["ci.", /starting and ending with a letter or digit/i],
		["a".repeat(49), /at most 48 characters/i],
	])("rejects invalid prefix %s", async (value, message) => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /new token/i }));
		await ue.type(screen.getByLabelText("Name prefix"), value);

		expect(await screen.findByRole("alert")).toHaveTextContent(message);
		expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();
	});

	test("shows a username preview for a valid prefix", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /new token/i }));
		await ue.type(screen.getByLabelText("Name prefix"), "billing-ci");

		expect(screen.getByText("billing-ci-xxxxxx")).toBeInTheDocument();
		expect(screen.queryByRole("alert")).not.toBeInTheDocument();
	});

	test("reveals username, token and etcdctl example after creation", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /new token/i }));
		await ue.type(screen.getByLabelText("Name prefix"), "billing-ci");
		await ue.click(screen.getByRole("button", { name: /namespaces/i }));
		await ue.click(screen.getByRole("button", { name: "production" }));
		await ue.keyboard("{Escape}");
		await ue.click(screen.getByRole("button", { name: "Create" }));

		expect(mutate).toHaveBeenCalledWith(
			expect.objectContaining({
				name: "billing-ci",
				namespaces: ["production"],
			}),
		);

		const dialog = await screen.findByRole("dialog");
		expect(within(dialog).getByText("Token created")).toBeInTheDocument();
		expect(within(dialog).getByLabelText("Username")).toHaveValue(
			"billing-ci-k7x2pq",
		);
		expect(within(dialog).getByLabelText("Token")).toHaveValue(
			"elara_secret_value",
		);
		expect(within(dialog).getByLabelText("Example")).toHaveValue(
			"etcdctl --endpoints=<host>:2379 --user billing-ci-k7x2pq:elara_secret_value get <key>",
		);
		expect(within(dialog).getByRole("alert")).toHaveTextContent(
			/shown only once/i,
		);
		expect(
			within(dialog).getByRole("button", { name: "Copy username" }),
		).toBeInTheDocument();
		expect(
			within(dialog).getByRole("button", { name: "Copy token" }),
		).toBeInTheDocument();
	});

	describe("expiry", () => {
		test("is empty by default and sends no expiry", async () => {
			const ue = userEvent.setup();
			renderDialog();
			await fillRequired(ue);

			expect(screen.getByLabelText("Expires at (optional)")).toHaveTextContent(
				"Never",
			);
			expect(screen.getByLabelText("Expiry time")).toBeDisabled();

			await ue.click(screen.getByRole("button", { name: "Create" }));
			expect(sentExpiry()).toBeUndefined();
		});

		test(`picking a day defaults the time to ${DEFAULT_EXPIRY_TIME}`, async () => {
			const ue = userEvent.setup();
			renderDialog();
			await fillRequired(ue);

			await ue.click(screen.getByLabelText("Expires at (optional)"));
			await ue.click(await todayButton());

			expect(screen.getByLabelText("Expiry time")).toHaveValue(
				DEFAULT_EXPIRY_TIME,
			);
			await ue.click(screen.getByRole("button", { name: "Create" }));

			const now = today();
			expect(sentExpiry()).toEqual(
				new Date(now.getFullYear(), now.getMonth(), now.getDate(), 23, 59),
			);
		});

		test("combines the picked day with the entered time", async () => {
			const ue = userEvent.setup();
			renderDialog();
			await fillRequired(ue);

			await ue.click(screen.getByLabelText("Expires at (optional)"));
			await ue.click(await todayButton());
			const time = screen.getByLabelText("Expiry time");
			await ue.type(time, "18:30", {
				initialSelectionStart: 0,
				initialSelectionEnd: DEFAULT_EXPIRY_TIME.length,
			});
			await ue.click(screen.getByRole("button", { name: "Create" }));

			const now = today();
			expect(sentExpiry()).toEqual(
				new Date(now.getFullYear(), now.getMonth(), now.getDate(), 18, 30),
			);
		});

		test("can be cleared after a day was picked", async () => {
			const ue = userEvent.setup();
			renderDialog();
			await fillRequired(ue);

			await ue.click(screen.getByLabelText("Expires at (optional)"));
			await ue.click(await todayButton());
			await ue.click(screen.getByRole("button", { name: "Clear expiry" }));

			expect(screen.getByLabelText("Expires at (optional)")).toHaveTextContent(
				"Never",
			);
			expect(screen.getByLabelText("Expiry time")).toHaveValue("");
			expect(screen.getByLabelText("Expiry time")).toBeDisabled();

			await ue.click(screen.getByRole("button", { name: "Create" }));
			expect(sentExpiry()).toBeUndefined();
		});
	});
});
