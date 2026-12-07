import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import {
	PersonalAccessTokenSchema,
	ScopeSchema,
} from "@/gen/elara/pat/v1/pat_pb";
import { TestProviders } from "@/test/test-utils";
import { PersonalAccessTokensSection } from "./personal-access-tokens-section";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		useQuery: vi.fn(),
		useMutation: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
	};
});

function mockList(state: {
	data?: unknown;
	error?: unknown;
	isLoading?: boolean;
}) {
	vi.mocked(useQuery).mockReturnValue({
		data: state.data,
		isLoading: state.isLoading ?? false,
		error: state.error ?? null,
		isFetching: false,
	} as unknown as ReturnType<typeof useQuery>);
}

function renderSection() {
	return render(
		<TestProviders>
			<PersonalAccessTokensSection email="alice@example.com" />
		</TestProviders>,
	);
}

describe("PersonalAccessTokensSection", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	test("explains PATs and offers to generate one", () => {
		mockList({ data: { pats: [] } });
		renderSection();

		expect(
			screen.getByRole("heading", { name: "Personal access tokens" }),
		).toBeInTheDocument();
		expect(
			screen.getByText("etcdctl --user=alice@example.com --password=<token>"),
		).toBeInTheDocument();
		expect(screen.getByText(/service tokens/i)).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: /generate token/i }),
		).toBeInTheDocument();
		expect(screen.getByText("No personal access tokens")).toBeInTheDocument();
	});

	test("lists the caller's PATs", () => {
		mockList({
			data: {
				pats: [
					create(PersonalAccessTokenSchema, {
						id: "pat-1",
						name: "laptop",
						scope: create(ScopeSchema, {}),
					}),
				],
			},
		});
		renderSection();

		expect(screen.getByRole("table")).toBeInTheDocument();
		expect(screen.getByText("laptop")).toBeInTheDocument();
	});

	test("shows skeletons while loading", () => {
		mockList({ isLoading: true });
		const { container } = renderSection();

		expect(
			container.querySelectorAll('[data-slot="skeleton"]').length,
		).toBeGreaterThan(0);
	});

	test("shows an error card on failure", () => {
		mockList({ error: { message: "boom" } });
		renderSection();

		expect(screen.getByText("boom")).toBeInTheDocument();
		expect(screen.queryByRole("table")).not.toBeInTheDocument();
	});
});
