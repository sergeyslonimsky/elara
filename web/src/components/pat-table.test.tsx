import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { render, screen, within } from "@testing-library/react";
import { describe, expect, test, vi } from "vite-plus/test";
import {
	PersonalAccessTokenSchema,
	ScopeSchema,
} from "@/gen/elara/pat/v1/pat_pb";
import { TestProviders } from "@/test/test-utils";
import { PATTable } from "./pat-table";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		useMutation: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
	};
});

const DAY = 24 * 60 * 60 * 1000;

const scoped = create(PersonalAccessTokenSchema, {
	id: "pat-1",
	name: "laptop",
	scope: create(ScopeSchema, {
		readOnly: true,
		namespaces: ["production", "staging"],
	}),
	createdAt: timestampFromDate(new Date(Date.now() - 2 * DAY)),
	expiresAt: timestampFromDate(new Date(Date.now() + 28 * DAY)),
	lastUsedAt: timestampFromDate(new Date(Date.now() - 2 * 60 * 60 * 1000)),
	lastUsedIp: "10.0.0.7",
});

const expired = create(PersonalAccessTokenSchema, {
	id: "pat-2",
	name: "old-script",
	scope: create(ScopeSchema, {}),
	createdAt: timestampFromDate(new Date(Date.now() - 40 * DAY)),
	expiresAt: timestampFromDate(new Date(Date.now() - DAY)),
});

function rowFor(name: string): HTMLElement {
	const row = screen.getByText(name).closest("tr");
	if (!row) throw new Error(`no row for ${name}`);
	return row;
}

describe("PATTable", () => {
	test("renders scope, expiry and last use", () => {
		render(
			<TestProviders>
				<PATTable pats={[scoped, expired]} emptyDescription="none" />
			</TestProviders>,
		);

		const first = within(rowFor("laptop"));
		expect(first.getByText("read-only")).toBeInTheDocument();
		expect(first.getByText("production")).toBeInTheDocument();
		expect(first.getByText("staging")).toBeInTheDocument();
		expect(first.getByText("2h ago · 10.0.0.7")).toBeInTheDocument();
		expect(first.queryByText("expired")).not.toBeInTheDocument();

		const second = within(rowFor("old-script"));
		expect(second.getByText("all namespaces")).toBeInTheDocument();
		expect(second.queryByText("read-only")).not.toBeInTheDocument();
		expect(second.getByText("expired")).toBeInTheDocument();
		expect(second.getByText("Never")).toBeInTheDocument();
		expect(
			second.getByRole("button", { name: "Revoke old-script" }),
		).toBeInTheDocument();
	});

	test("renders the empty state", () => {
		render(
			<TestProviders>
				<PATTable pats={[]} emptyDescription="Nothing here yet." />
			</TestProviders>,
		);

		expect(screen.getByText("No personal access tokens")).toBeInTheDocument();
		expect(screen.getByText("Nothing here yet.")).toBeInTheDocument();
		expect(screen.queryByRole("table")).not.toBeInTheDocument();
	});
});
