import { create } from "@bufbuild/protobuf";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { endOfDay, format } from "date-fns";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { NamespaceSchema } from "@/gen/elara/namespace/v1/namespace_pb";
import {
	PersonalAccessTokenSchema,
	ScopeSchema,
} from "@/gen/elara/pat/v1/pat_pb";
import {
	type IssuePATRequest,
	type IssuePATResponse,
	IssuePATResponseSchema,
} from "@/gen/elara/pat/v1/pat_service_pb";
import { TestProviders } from "@/test/test-utils";
import { IssuePATDialog } from "./issue-pat-dialog";
import { DAY_MS } from "./pat-expiry";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useQuery: vi.fn(), useMutation: vi.fn() };
});

const response = create(IssuePATResponseSchema, {
	pat: create(PersonalAccessTokenSchema, {
		id: "pat-1",
		name: "laptop",
		scope: create(ScopeSchema, { readOnly: true, namespaces: ["production"] }),
	}),
	secret: "elp_secret_value",
});

interface CallOptions {
	onSuccess?: (data: IssuePATResponse) => void;
	onError?: (err: Error) => void;
}

const limits = { defaultTtlMs: 30 * DAY_MS, maxTtlMs: 365 * DAY_MS };

const mutate = vi.fn<(vars: IssuePATRequest) => void>();
const resetMutation = vi.fn();
let outcome: "success" | "tooLong" | "deferred" = "success";
let pending: CallOptions | undefined;

function renderDialog() {
	render(
		<TestProviders>
			<IssuePATDialog email="alice@example.com" limits={limits} />
		</TestProviders>,
	);
}

function issuedRequest(): IssuePATRequest {
	const call = mutate.mock.calls[0];
	if (!call) throw new Error("IssuePAT was not called");
	return call[0];
}

async function openAndName(ue: ReturnType<typeof userEvent.setup>) {
	await ue.click(screen.getByRole("button", { name: /generate token/i }));
	await ue.type(screen.getByLabelText("Name"), "laptop");
}

describe("IssuePATDialog", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		outcome = "success";
		pending = undefined;
		vi.mocked(useQuery).mockReturnValue({
			data: {
				namespaces: [create(NamespaceSchema, { name: "production" })],
				pagination: { total: 1 },
			},
			isFetching: false,
		} as unknown as ReturnType<typeof useQuery>);
		vi.mocked(useMutation).mockImplementation((() => ({
			mutate: (vars: IssuePATRequest, opts: CallOptions) => {
				mutate(vars);
				if (outcome === "success") {
					opts.onSuccess?.(response);
				} else if (outcome === "tooLong") {
					opts.onError?.(
						new ConnectError(
							"expires_at must be at most 1 year from now",
							Code.InvalidArgument,
						),
					);
				} else {
					pending = opts;
				}
			},
			reset: resetMutation,
			isPending: false,
		})) as unknown as typeof useMutation);
	});

	test("requires a name", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /generate token/i }));
		expect(screen.getByRole("button", { name: "Generate" })).toBeDisabled();

		await ue.type(screen.getByLabelText("Name"), "x");
		await ue.clear(screen.getByLabelText("Name"));
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Name is required",
		);
	});

	test("rejects a name over 128 characters", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /generate token/i }));
		await ue.click(screen.getByLabelText("Name"));
		await ue.paste("a".repeat(129));

		expect(await screen.findByRole("alert")).toHaveTextContent(
			/at most 128 characters/i,
		);
		expect(screen.getByRole("button", { name: "Generate" })).toBeDisabled();
	});

	test("offers the server default and maximum, default selected", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /generate token/i }));

		expect(
			screen.getByRole("radio", { name: "Default (30 days)" }),
		).toBeChecked();
		expect(
			screen.getByRole("radio", { name: "Maximum (365 days)" }),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("radio", { name: "30 days" }),
		).not.toBeInTheDocument();
		expect(screen.queryByLabelText("Expiry date")).not.toBeInTheDocument();
	});

	test("the default sends no expiry and an empty scope means all namespaces", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await openAndName(ue);
		await ue.click(screen.getByRole("button", { name: "Generate" }));

		const vars = issuedRequest();
		expect(vars.expiresAt).toBeUndefined();
		expect(vars.scope?.namespaces).toEqual([]);
		expect(vars.scope?.readOnly).toBe(false);
	});

	test("issues a scoped PAT and shows the secret exactly once", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await openAndName(ue);
		await ue.click(screen.getByRole("radio", { name: "90 days" }));
		await ue.click(screen.getByRole("checkbox", { name: "Read-only" }));
		await ue.click(
			screen.getByRole("button", { name: /namespaces \(optional\)/i }),
		);
		await ue.click(screen.getByRole("button", { name: "production" }));
		await ue.keyboard("{Escape}");
		const before = Date.now();
		await ue.click(screen.getByRole("button", { name: "Generate" }));
		const after = Date.now();

		const vars = issuedRequest();
		expect(vars.name).toBe("laptop");
		expect(vars.scope?.readOnly).toBe(true);
		expect(vars.scope?.namespaces).toEqual(["production"]);
		if (!vars.expiresAt) throw new Error("expiresAt not sent");
		const sentMs = timestampDate(vars.expiresAt).getTime();
		expect(sentMs).toBeGreaterThanOrEqual(before + 90 * DAY_MS);
		expect(sentMs).toBeLessThanOrEqual(after + 90 * DAY_MS);

		const dialog = await screen.findByRole("dialog");
		expect(within(dialog).getByText("Token generated")).toBeInTheDocument();
		expect(within(dialog).getByLabelText("Token")).toHaveValue(
			"elp_secret_value",
		);
		expect(within(dialog).getByLabelText("Example")).toHaveValue(
			"etcdctl --endpoints=<host>:2379 --user=alice@example.com --password=elp_secret_value get /production/ --prefix",
		);

		await ue.click(within(dialog).getByRole("button", { name: "Done" }));
		expect(resetMutation).toHaveBeenCalled();
		await ue.click(screen.getByRole("button", { name: /generate token/i }));

		expect(
			screen.queryByDisplayValue("elp_secret_value"),
		).not.toBeInTheDocument();
		expect(screen.getByLabelText("Name")).toHaveValue("");
	});

	test("the maximum preset sends now + max TTL", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await openAndName(ue);
		await ue.click(screen.getByRole("radio", { name: "Maximum (365 days)" }));
		const before = Date.now();
		await ue.click(screen.getByRole("button", { name: "Generate" }));

		const { expiresAt } = issuedRequest();
		if (!expiresAt) throw new Error("expiresAt not sent");
		expect(timestampDate(expiresAt).getTime()).toBeGreaterThanOrEqual(
			before + 365 * DAY_MS,
		);
	});

	test("a request answered after the dialog closed never reveals its secret", async () => {
		const ue = userEvent.setup();
		outcome = "deferred";
		renderDialog();

		await openAndName(ue);
		await ue.click(screen.getByRole("button", { name: "Generate" }));
		await ue.keyboard("{Escape}");
		expect(resetMutation).toHaveBeenCalled();

		act(() => pending?.onSuccess?.(response));
		await ue.click(screen.getByRole("button", { name: /generate token/i }));

		expect(screen.queryByText("Token generated")).not.toBeInTheDocument();
		expect(
			screen.queryByDisplayValue("elp_secret_value"),
		).not.toBeInTheDocument();
	});

	test("a custom expiry needs a picked date and expires at its end", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await openAndName(ue);
		await ue.click(screen.getByRole("radio", { name: "Custom date" }));
		expect(screen.getByRole("button", { name: "Generate" })).toBeDisabled();

		const trigger = screen.getByRole("button", { name: "Expiry date" });
		expect(trigger).toHaveTextContent("Pick a date");
		// Required when shown: there is nothing to clear.
		expect(
			screen.queryByRole("button", { name: "Clear date" }),
		).not.toBeInTheDocument();

		await ue.click(trigger);
		const today = new Date();
		await ue.click(
			screen.getByRole("button", { name: new RegExp(format(today, "PPPP")) }),
		);
		expect(trigger).toHaveTextContent(format(today, "PP"));
		await waitFor(() =>
			expect(screen.getByRole("button", { name: "Generate" })).toBeEnabled(),
		);
		expect(screen.queryByRole("alert")).not.toBeInTheDocument();

		await ue.click(screen.getByRole("button", { name: "Generate" }));
		const { expiresAt } = issuedRequest();
		if (!expiresAt) throw new Error("expiresAt not sent");
		expect(timestampDate(expiresAt).getTime()).toBe(endOfDay(today).getTime());
	});

	test("switching away from a custom date drops its validation error", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await openAndName(ue);
		await ue.click(screen.getByRole("radio", { name: "Custom date" }));
		expect(screen.getByRole("button", { name: "Generate" })).toBeDisabled();

		await ue.click(screen.getByRole("radio", { name: "7 days" }));
		expect(
			screen.queryByRole("button", { name: "Expiry date" }),
		).not.toBeInTheDocument();
		await waitFor(() =>
			expect(screen.getByRole("button", { name: "Generate" })).toBeEnabled(),
		);
		expect(screen.queryByRole("alert")).not.toBeInTheDocument();
	});

	test("shows the server's rejection in the form", async () => {
		const ue = userEvent.setup();
		outcome = "tooLong";
		renderDialog();

		await openAndName(ue);
		await ue.click(screen.getByRole("button", { name: "Generate" }));

		expect(await screen.findByRole("alert")).toHaveTextContent(
			"expires_at must be at most 1 year from now",
		);
		expect(screen.queryByText("Token generated")).not.toBeInTheDocument();
	});
});
