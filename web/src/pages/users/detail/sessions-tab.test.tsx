import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { useQuery } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import {
	SessionSchema,
	SessionStatus,
} from "@/gen/elara/session/v1/session_pb";
import {
	listSessionEvents,
	listUserSessions,
} from "@/gen/elara/session/v1/session_service-SessionService_connectquery";
import { TestProviders } from "@/test/test-utils";
import { SessionsTab } from "./sessions-tab";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		useQuery: vi.fn(),
		useMutation: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
	};
});

const USER_ID = "00000000-0000-0000-0000-0000000000b2";

function mockQueries(sessions: { data?: unknown; error?: unknown }) {
	vi.mocked(useQuery).mockImplementation(((method: unknown) => {
		if (method === listUserSessions) {
			return {
				data: sessions.data,
				isLoading: false,
				error: sessions.error ?? null,
			};
		}
		return {
			data: { events: [], pagination: { total: 0 } },
			isLoading: false,
			error: null,
		};
	}) as unknown as typeof useQuery);
}

function renderTab() {
	render(
		<TestProviders>
			<SessionsTab userId={USER_ID} />
		</TestProviders>,
	);
}

describe("SessionsTab", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	test("lists every session with its status; terminate only active ones", () => {
		mockQueries({
			data: {
				sessions: [
					create(SessionSchema, {
						handle: "active0000000000",
						status: SessionStatus.ACTIVE,
					}),
					create(SessionSchema, {
						handle: "revoked000000000",
						status: SessionStatus.REVOKED,
					}),
					create(SessionSchema, {
						handle: "expired000000000",
						status: SessionStatus.EXPIRED,
					}),
				],
			},
		});
		renderTab();

		expect(screen.getByText("active")).toBeInTheDocument();
		expect(screen.getByText("revoked")).toBeInTheDocument();
		expect(screen.getByText("expired")).toBeInTheDocument();
		expect(
			screen.getAllByRole("button", { name: "Terminate session" }),
		).toHaveLength(1);
		expect(
			screen.getByRole("heading", { name: "Session activity" }),
		).toBeInTheDocument();
		expect(vi.mocked(useQuery)).toHaveBeenCalledWith(
			listUserSessions,
			{ userId: USER_ID },
			expect.objectContaining({ enabled: true }),
		);
		expect(vi.mocked(useQuery)).toHaveBeenCalledWith(
			listSessionEvents,
			expect.objectContaining({ userId: USER_ID }),
		);
	});

	test("explains a server-side refusal instead of an error", () => {
		mockQueries({
			error: new ConnectError("forbidden", Code.PermissionDenied),
		});
		renderTab();

		expect(
			screen.getByText(/cannot manage this user's sessions/i),
		).toBeInTheDocument();
		expect(screen.queryByRole("table")).not.toBeInTheDocument();
	});

	test("shows other errors", () => {
		mockQueries({ error: new ConnectError("boom", Code.Internal) });
		renderTab();

		expect(screen.getByText(/boom/)).toBeInTheDocument();
	});
});
