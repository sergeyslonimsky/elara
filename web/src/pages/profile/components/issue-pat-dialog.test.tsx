import { create } from "@bufbuild/protobuf";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { addDays, endOfDay } from "date-fns";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { NamespaceSchema } from "@/gen/elara/namespace/v1/namespace_pb";
import {
	PersonalAccessTokenSchema,
	ScopeSchema,
} from "@/gen/elara/pat/v1/pat_pb";
import {
	type IssuePATRequest,
	IssuePATResponseSchema,
} from "@/gen/elara/pat/v1/pat_service_pb";
import { TestProviders } from "@/test/test-utils";
import { IssuePATDialog, resolveExpiry } from "./issue-pat-dialog";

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

type MutationOptions = {
	onSuccess?: (data: typeof response, vars: IssuePATRequest) => void;
	onError?: (err: Error) => void;
};

const mutate = vi.fn<(vars: IssuePATRequest) => void>();
let mutationOutcome: "success" | "tooLong" = "success";

function renderDialog() {
	render(
		<TestProviders>
			<IssuePATDialog email="alice@example.com" />
		</TestProviders>,
	);
}

function issuedRequest(): IssuePATRequest {
	const call = mutate.mock.calls[0];
	if (!call) throw new Error("IssuePAT was not called");
	return call[0];
}

describe("resolveExpiry", () => {
	const now = new Date(2026, 11, 7, 10, 0, 0);

	test.each([
		["7d", 7],
		["30d", 30],
		["90d", 90],
		["1y", 365],
	] as const)("preset %s adds %i days", (choice, days) => {
		expect(resolveExpiry(choice, "", now)).toEqual(addDays(now, days));
	});

	test("a custom date expires at the end of that day", () => {
		expect(resolveExpiry("custom", "2027-01-15", now)).toEqual(
			endOfDay(new Date(2027, 0, 15)),
		);
	});

	test("an empty custom date resolves to null", () => {
		expect(resolveExpiry("custom", "", now)).toBeNull();
	});
});

describe("IssuePATDialog", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		mutationOutcome = "success";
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
			mutate: (vars: IssuePATRequest) => {
				mutate(vars);
				if (mutationOutcome === "success") {
					opts.onSuccess?.(response, vars);
				} else {
					opts.onError?.(
						new ConnectError(
							"expires_at must be at most 1 year from now",
							Code.InvalidArgument,
						),
					);
				}
			},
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

	test("defaults the expiry to 30 days", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /generate token/i }));

		expect(screen.getByRole("radio", { name: "30 days" })).toBeChecked();
		expect(screen.queryByLabelText("Expiry date")).not.toBeInTheDocument();
	});

	test("issues a scoped PAT and shows the secret exactly once", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /generate token/i }));
		await ue.type(screen.getByLabelText("Name"), "laptop");
		await ue.click(screen.getByRole("radio", { name: "90 days" }));
		await ue.click(screen.getByRole("checkbox", { name: "Read-only" }));
		await ue.click(
			screen.getByRole("button", { name: /namespaces \(optional\)/i }),
		);
		await ue.click(screen.getByRole("button", { name: "production" }));
		await ue.keyboard("{Escape}");
		const before = Date.now();
		await ue.click(screen.getByRole("button", { name: "Generate" }));

		const vars = issuedRequest();
		expect(vars.name).toBe("laptop");
		expect(vars.scope?.readOnly).toBe(true);
		expect(vars.scope?.namespaces).toEqual(["production"]);
		if (!vars.expiresAt) throw new Error("expiresAt not sent");
		const sentMs = timestampDate(vars.expiresAt).getTime();
		expect(sentMs).toBeGreaterThanOrEqual(addDays(before, 90).getTime() - 1000);
		expect(sentMs).toBeLessThanOrEqual(addDays(Date.now(), 90).getTime());

		const dialog = await screen.findByRole("dialog");
		expect(within(dialog).getByText("Token generated")).toBeInTheDocument();
		expect(within(dialog).getByLabelText("Token")).toHaveValue(
			"elp_secret_value",
		);
		expect(within(dialog).getByLabelText("Example")).toHaveValue(
			"etcdctl --endpoints=<host>:2379 --user=alice@example.com --password=elp_secret_value get /production/ --prefix",
		);
		expect(within(dialog).getByRole("alert")).toHaveTextContent(
			/won't see it again/i,
		);

		await ue.click(within(dialog).getByRole("button", { name: "Done" }));
		await ue.click(screen.getByRole("button", { name: /generate token/i }));

		expect(
			screen.queryByDisplayValue("elp_secret_value"),
		).not.toBeInTheDocument();
		expect(screen.getByLabelText("Name")).toHaveValue("");
	});

	test("an empty namespace selection means all namespaces", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /generate token/i }));
		await ue.type(screen.getByLabelText("Name"), "ci");
		await ue.click(screen.getByRole("button", { name: "Generate" }));

		expect(issuedRequest().scope?.namespaces).toEqual([]);
		expect(issuedRequest().scope?.readOnly).toBe(false);
	});

	test("a custom expiry needs a future date", async () => {
		const ue = userEvent.setup();
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /generate token/i }));
		await ue.type(screen.getByLabelText("Name"), "laptop");
		await ue.click(screen.getByRole("radio", { name: "Custom date" }));

		expect(screen.getByRole("button", { name: "Generate" })).toBeDisabled();

		await ue.type(screen.getByLabelText("Expiry date"), "2000-01-01");
		expect(await screen.findByRole("alert")).toHaveTextContent(
			/date in the future/i,
		);
		expect(screen.getByRole("button", { name: "Generate" })).toBeDisabled();

		await ue.click(screen.getByRole("radio", { name: "7 days" }));
		await waitFor(() =>
			expect(screen.queryByRole("alert")).not.toBeInTheDocument(),
		);
		expect(screen.getByRole("button", { name: "Generate" })).toBeEnabled();
	});

	test("shows the server's rejection in the form", async () => {
		const ue = userEvent.setup();
		mutationOutcome = "tooLong";
		renderDialog();

		await ue.click(screen.getByRole("button", { name: /generate token/i }));
		await ue.type(screen.getByLabelText("Name"), "laptop");
		await ue.click(screen.getByRole("button", { name: "Generate" }));

		expect(await screen.findByRole("alert")).toHaveTextContent(
			"expires_at must be at most 1 year from now",
		);
		expect(screen.queryByText("Token generated")).not.toBeInTheDocument();
	});
});
