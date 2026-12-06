import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { render, screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vite-plus/test";
import {
	type ClientEvent,
	ClientEventSchema,
	ClientSchema,
} from "@/gen/elara/clients/v1/clients_pb";
import { getClient } from "@/gen/elara/clients/v1/clients_service-ClientsService_connectquery";
import { GetClientResponseSchema } from "@/gen/elara/clients/v1/clients_service_pb";
import { useWatchClient } from "@/hooks/use-watch-client";
import { TestProviders } from "@/test/test-utils";
import { ClientDetailPage } from "./index";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		useQuery: vi.fn(),
	};
});

vi.mock("@/hooks/use-watch-client", () => ({
	useWatchClient: vi.fn(),
}));

type UseQueryResult = ReturnType<typeof useQuery>;
type WatchState = ReturnType<typeof useWatchClient>;

const BASE = new Date("2026-01-01T12:00:00Z").getTime();

function event(key: string, offsetMs: number): ClientEvent {
	return create(ClientEventSchema, {
		key,
		method: "Range",
		timestamp: timestampFromMs(BASE + offsetMs),
	});
}

const client = create(ClientSchema, {
	id: "c1",
	clientName: "billing-svc",
	connectedAt: timestampFromMs(BASE - 60_000),
});

function mockQuery(recentEvents: ClientEvent[]) {
	vi.mocked(useQuery).mockImplementation(
		(method: unknown) =>
			({
				data:
					method === getClient
						? create(GetClientResponseSchema, { client, recentEvents })
						: undefined,
				isLoading: false,
				error: null,
			}) as unknown as UseQueryResult,
	);
}

function mockLive(events: ClientEvent[]) {
	vi.mocked(useWatchClient).mockReturnValue({
		snapshot: undefined,
		events,
		status: "connected",
	} satisfies WatchState);
}

function renderPage() {
	return render(
		<TestProviders initialEntries={["/clients/c1"]}>
			<Routes>
				<Route path="/clients/:id" element={<ClientDetailPage />} />
			</Routes>
		</TestProviders>,
	);
}

// activityKeys returns the Key column of the activity table, top to bottom.
function activityKeys(): string[] {
	const rows = within(screen.getByRole("table")).getAllByRole("row").slice(1);
	return rows.map(
		(row) => within(row).getAllByRole("cell")[2].textContent ?? "",
	);
}

describe("ClientDetailPage", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("lists the initial server events newest first", () => {
		mockQuery([event("/a", 1_000), event("/b", 2_000), event("/c", 3_000)]);
		mockLive([]);

		renderPage();

		expect(
			screen.getByRole("heading", { name: "Client Detail" }),
		).toBeInTheDocument();
		expect(activityKeys()).toEqual(["/c", "/b", "/a"]);
	});

	it("prepends only live events newer than the initial snapshot", () => {
		mockQuery([event("/a", 1_000), event("/b", 2_000)]);
		// Live events arrive newest-first; "/b" is already in the snapshot.
		mockLive([event("/e", 5_000), event("/d", 4_000), event("/b", 2_000)]);

		renderPage();

		expect(activityKeys()).toEqual(["/e", "/d", "/b", "/a"]);
	});

	it("shows the empty state when there is no activity", () => {
		mockQuery([]);
		mockLive([]);

		renderPage();

		expect(screen.getByText("No activity yet")).toBeInTheDocument();
	});
});
