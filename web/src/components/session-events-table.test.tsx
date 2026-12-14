import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { format } from "date-fns";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import {
	SessionEventSchema,
	SessionEventType,
} from "@/gen/elara/session/v1/session_pb";
import { listSessionEvents } from "@/gen/elara/session/v1/session_service-SessionService_connectquery";
import { TestProviders } from "@/test/test-utils";
import {
	buildSessionEventsRequest,
	SessionEventsTable,
} from "./session-events-table";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useQuery: vi.fn() };
});

const USER_ID = "00000000-0000-0000-0000-0000000000b2";

const events = [
	create(SessionEventSchema, {
		id: "e1",
		sessionHandle: "AAAAAAAAAAAAAAAA",
		userId: USER_ID,
		type: SessionEventType.REVOKED_BY_ADMIN,
		reason: "left the company",
		timestamp: timestampFromDate(new Date()),
	}),
];

function mockQueries() {
	vi.mocked(useQuery).mockReturnValue({
		data: { events, pagination: { total: 1 } },
		isLoading: false,
		error: null,
		isFetching: false,
	} as unknown as ReturnType<typeof useQuery>);
}

/** The ListSessionEvents request of the latest render. */
function lastEventsRequest(): Record<string, unknown> {
	const calls = vi
		.mocked(useQuery)
		.mock.calls.filter(([method]) => method === listSessionEvents);
	return calls[calls.length - 1][1] as Record<string, unknown>;
}

/** The calendar's button for a day, found by its accessible date label. */
function dayButton(day: Date) {
	return screen.findByRole("button", { name: new RegExp(format(day, "PPPP")) });
}

describe("buildSessionEventsRequest", () => {
	test("maps an inclusive local day range onto from (incl.) / to (excl.)", () => {
		const req = buildSessionEventsRequest(
			{
				userId: USER_ID,
				type: SessionEventType.CREATED,
				fromDay: "2026-12-01",
				toDay: "2026-12-03",
			},
			{ limit: 20, offset: 40 },
		);

		expect(req.userId).toBe(USER_ID);
		expect(req.type).toBe(SessionEventType.CREATED);
		expect(req.pagination).toEqual({ limit: 20, offset: 40 });
		expect(req.from).toEqual(timestampFromDate(new Date(2026, 11, 1)));
		expect(req.to).toEqual(timestampFromDate(new Date(2026, 11, 4)));
	});

	test("leaves unset filters out", () => {
		const req = buildSessionEventsRequest(
			{
				userId: "",
				type: SessionEventType.UNSPECIFIED,
				fromDay: "",
				toDay: "",
			},
			{ limit: 20, offset: 0 },
		);

		expect(req.userId).toBe("");
		expect(req.type).toBe(SessionEventType.UNSPECIFIED);
		expect(req.from).toBeUndefined();
		expect(req.to).toBeUndefined();
	});
});

describe("SessionEventsTable", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		mockQueries();
	});

	test("pinned to a user: lists events without a user filter or column", () => {
		render(
			<TestProviders>
				<SessionEventsTable userId={USER_ID} />
			</TestProviders>,
		);

		expect(screen.getByText("Revoked by admin")).toBeInTheDocument();
		expect(screen.getByText("left the company")).toBeInTheDocument();
		expect(
			screen.queryByRole("columnheader", { name: "User" }),
		).not.toBeInTheDocument();
		expect(lastEventsRequest()).toMatchObject({
			userId: USER_ID,
			type: SessionEventType.UNSPECIFIED,
			pagination: { offset: 0 },
		});
	});

	test("global view shows who each event belongs to", () => {
		render(
			<TestProviders>
				<SessionEventsTable />
			</TestProviders>,
		);

		expect(
			screen.getByRole("columnheader", { name: "User" }),
		).toBeInTheDocument();
		expect(screen.getByRole("link", { name: USER_ID })).toHaveAttribute(
			"href",
			`/users/${USER_ID}`,
		);
		expect(lastEventsRequest()).toMatchObject({ userId: "" });
	});

	test("date filters map to the request's from/to", async () => {
		const ue = userEvent.setup();
		render(
			<TestProviders>
				<SessionEventsTable userId={USER_ID} />
			</TestProviders>,
		);

		// The pickers open on the current month; use its first two days.
		const now = new Date();
		const first = new Date(now.getFullYear(), now.getMonth(), 1);
		const second = new Date(now.getFullYear(), now.getMonth(), 2);

		await ue.click(screen.getByLabelText("From"));
		await ue.click(await dayButton(first));
		await waitFor(() =>
			expect(screen.queryByRole("grid")).not.toBeInTheDocument(),
		);
		await ue.click(screen.getByLabelText("To"));
		await ue.click(await dayButton(second));

		let req = lastEventsRequest();
		expect(req.from).toEqual(timestampFromDate(first));
		expect(req.to).toEqual(
			timestampFromDate(new Date(now.getFullYear(), now.getMonth(), 3)),
		);

		await ue.click(screen.getByRole("button", { name: "Clear from date" }));
		req = lastEventsRequest();
		expect(req.from).toBeUndefined();
		expect(req.to).toBeDefined();
	});

	test("event type filter maps to the request's type", async () => {
		const ue = userEvent.setup();
		render(
			<TestProviders>
				<SessionEventsTable userId={USER_ID} />
			</TestProviders>,
		);

		await ue.click(screen.getByLabelText("Event type"));
		await ue.click(
			await screen.findByRole("option", { name: "Revoked (cascade)" }),
		);

		expect(lastEventsRequest()).toMatchObject({
			type: SessionEventType.REVOKED_CASCADE,
		});
	});
});
