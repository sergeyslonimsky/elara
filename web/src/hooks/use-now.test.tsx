import { act, render, screen } from "@testing-library/react";
import {
	afterEach,
	beforeEach,
	describe,
	expect,
	it,
	vi,
} from "vite-plus/test";
import { TestProviders } from "@/test/test-utils";
import { useNow } from "./use-now";

function Clock() {
	const now = useNow();
	return <output aria-label="now">{now}</output>;
}

describe("useNow", () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.setSystemTime(new Date("2026-01-01T00:00:00Z"));
	});

	afterEach(() => {
		vi.useRealTimers();
	});

	it("returns the current time and advances every second", () => {
		const start = new Date("2026-01-01T00:00:00Z").getTime();
		render(
			<TestProviders>
				<Clock />
			</TestProviders>,
		);

		expect(screen.getByRole("status", { name: "now" })).toHaveTextContent(
			String(start),
		);

		act(() => {
			vi.advanceTimersByTime(1_000);
		});

		expect(screen.getByRole("status", { name: "now" })).toHaveTextContent(
			String(start + 1_000),
		);
	});
});
