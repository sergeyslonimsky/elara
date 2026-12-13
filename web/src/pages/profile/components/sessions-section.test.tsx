import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { SessionSchema } from "@/gen/elara/session/v1/session_pb";
import { TestProviders } from "@/test/test-utils";
import { SessionsSection } from "./sessions-section";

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
			<SessionsSection />
		</TestProviders>,
	);
}

const logoutOthers = { name: "Log out everywhere else" } as const;

describe("SessionsSection", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	test("lists my sessions with the current one marked", () => {
		mockList({
			data: {
				sessions: [
					create(SessionSchema, {
						handle: "current000000000",
						userAgent: "Firefox",
						current: true,
					}),
					create(SessionSchema, {
						handle: "other00000000000",
						userAgent: "Chrome",
					}),
				],
			},
		});
		renderSection();

		expect(
			screen.getByRole("heading", { name: "Sessions" }),
		).toBeInTheDocument();
		const [current, other] = screen.getAllByRole("row").slice(1);
		expect(within(current).getByText("Firefox")).toBeInTheDocument();
		expect(within(current).getByText("This session")).toBeInTheDocument();
		expect(
			within(current).getByRole("button", { name: "Sign out this session" }),
		).toBeInTheDocument();
		expect(within(other).getByText("Chrome")).toBeInTheDocument();
		expect(within(other).queryByText("This session")).not.toBeInTheDocument();
		expect(
			within(other).getByRole("button", { name: "Revoke session" }),
		).toBeInTheDocument();
		expect(screen.getByRole("button", logoutOthers)).toBeEnabled();
	});

	test("disables log out everywhere else when only this session exists", () => {
		mockList({
			data: {
				sessions: [create(SessionSchema, { handle: "x", current: true })],
			},
		});
		renderSection();

		expect(screen.getByRole("button", logoutOthers)).toBeDisabled();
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
