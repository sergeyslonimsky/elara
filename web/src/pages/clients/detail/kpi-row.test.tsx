import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { act, render, screen } from "@testing-library/react";
import {
	afterEach,
	beforeEach,
	describe,
	expect,
	it,
	vi,
} from "vite-plus/test";
import { ClientSchema } from "@/gen/elara/clients/v1/clients_pb";
import { TestProviders } from "@/test/test-utils";
import { KpiRow } from "./kpi-row";

const NOW = new Date("2026-01-01T12:00:00Z").getTime();

describe("KpiRow", () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.setSystemTime(NOW);
	});

	afterEach(() => {
		vi.useRealTimers();
	});

	it("renders the request, error and watch counters", () => {
		const client = create(ClientSchema, {
			connectedAt: timestampFromMs(NOW - 5_000),
			requestCounts: { Range: 1200n, Put: 34n },
			errorCount: 3n,
			activeWatches: 7,
		});

		render(
			<TestProviders>
				<KpiRow client={client} isActive />
			</TestProviders>,
		);

		expect(screen.getByText("Requests")).toBeInTheDocument();
		expect(screen.getByText((1234).toLocaleString())).toBeInTheDocument();
		expect(screen.getByText("3")).toBeInTheDocument();
		expect(screen.getByText("7")).toBeInTheDocument();
	});

	it("ticks the uptime of an active client every second", () => {
		const client = create(ClientSchema, {
			connectedAt: timestampFromMs(NOW - 65_000),
			lastActivityAt: timestampFromMs(NOW - 2_000),
		});

		render(
			<TestProviders>
				<KpiRow client={client} isActive />
			</TestProviders>,
		);

		expect(screen.getByText("Uptime")).toBeInTheDocument();
		expect(screen.getByText("1m 5s")).toBeInTheDocument();
		expect(screen.getByText("live")).toBeInTheDocument();

		act(() => {
			vi.advanceTimersByTime(1_000);
		});
		expect(screen.getByText("1m 6s")).toBeInTheDocument();
		expect(screen.queryByText("1m 5s")).not.toBeInTheDocument();

		act(() => {
			vi.advanceTimersByTime(3_000);
		});
		expect(screen.getByText("1m 9s")).toBeInTheDocument();
	});

	it("freezes the uptime of a disconnected client at its disconnect time", () => {
		const client = create(ClientSchema, {
			connectedAt: timestampFromMs(NOW - 2 * 3_600_000),
			disconnectedAt: timestampFromMs(NOW - 3_600_000 + 5 * 60_000),
		});

		render(
			<TestProviders>
				<KpiRow client={client} isActive={false} />
			</TestProviders>,
		);

		// Connected for 1h 5m before disconnecting.
		expect(screen.getByText("1h 5m")).toBeInTheDocument();

		act(() => {
			vi.advanceTimersByTime(10 * 60_000);
		});
		expect(screen.getByText("1h 5m")).toBeInTheDocument();
		expect(screen.queryByText("live")).not.toBeInTheDocument();
		// No recorded activity renders a placeholder.
		expect(screen.getByText("—")).toBeInTheDocument();
	});
});
