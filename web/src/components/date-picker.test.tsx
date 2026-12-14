import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, test, vi } from "vite-plus/test";
import { Label } from "@/components/ui/label";
import { TestProviders } from "@/test/test-utils";
import { DatePicker, formatDay, parseDay } from "./date-picker";

function renderPicker(props: Partial<Parameters<typeof DatePicker>[0]> = {}) {
	const onChange = vi.fn<(value: string) => void>();
	render(
		<TestProviders>
			<Label htmlFor="dp">Day</Label>
			<DatePicker id="dp" value="" onChange={onChange} {...props} />
		</TestProviders>,
	);
	return onChange;
}

/** A controlled picker, so a selection is reflected back in the trigger. */
function Controlled(props: Readonly<{ initial: string; clearable?: boolean }>) {
	const [value, setValue] = useState(props.initial);
	return (
		<>
			<Label htmlFor="dp">Day</Label>
			<DatePicker
				id="dp"
				value={value}
				onChange={setValue}
				clearable={props.clearable}
			/>
			<output aria-label="Value">{value}</output>
		</>
	);
}

describe("parseDay / formatDay", () => {
	test("round-trip a local calendar day without UTC shifting", () => {
		const date = parseDay("2026-03-15");
		expect(date).toEqual(new Date(2026, 2, 15));
		if (!date) throw new Error("not parsed");
		expect(formatDay(date)).toBe("2026-03-15");
	});

	test("empty or invalid input gives undefined", () => {
		expect(parseDay("")).toBeUndefined();
		expect(parseDay(undefined)).toBeUndefined();
		expect(parseDay("not-a-date")).toBeUndefined();
	});
});

describe("DatePicker", () => {
	test("shows the placeholder and is reachable through its label", () => {
		renderPicker({ placeholder: "Any day" });

		const trigger = screen.getByLabelText("Day");
		expect(trigger).toHaveTextContent("Any day");
	});

	test("shows the picked day formatted", () => {
		renderPicker({ value: "2026-03-15" });

		expect(screen.getByLabelText("Day")).toHaveTextContent("Mar 15, 2026");
	});

	test("selecting a day reports it as yyyy-MM-dd and closes the popover", async () => {
		const ue = userEvent.setup();
		const onChange = renderPicker({ value: "2026-03-15" });

		await ue.click(screen.getByLabelText("Day"));
		await ue.click(
			await screen.findByRole("button", { name: /March 18th, 2026/ }),
		);

		expect(onChange).toHaveBeenCalledWith("2026-03-18");
		await waitFor(() =>
			expect(screen.queryByRole("grid")).not.toBeInTheDocument(),
		);
	});

	test("disables days outside min and max", async () => {
		const ue = userEvent.setup();
		const onChange = renderPicker({
			value: "2026-03-15",
			min: "2026-03-10",
			max: "2026-03-20",
		});

		await ue.click(screen.getByLabelText("Day"));
		await screen.findByRole("grid");

		expect(
			screen.getByRole("button", { name: /March 9th, 2026/ }),
		).toBeDisabled();
		expect(
			screen.getByRole("button", { name: /March 21st, 2026/ }),
		).toBeDisabled();
		expect(
			screen.getByRole("button", { name: /March 10th, 2026/ }),
		).toBeEnabled();
		expect(
			screen.getByRole("button", { name: /March 20th, 2026/ }),
		).toBeEnabled();
		expect(onChange).not.toHaveBeenCalled();
	});

	test("the clear control resets the value to empty", async () => {
		const ue = userEvent.setup();
		render(
			<TestProviders>
				<Controlled initial="2026-03-15" clearable />
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: "Clear date" }));

		expect(screen.getByLabelText("Value")).toHaveTextContent(/^$/);
		expect(screen.getByLabelText("Day")).toHaveTextContent("Pick a date");
		expect(
			screen.queryByRole("button", { name: "Clear date" }),
		).not.toBeInTheDocument();
	});

	test("offers no clear control unless clearable", () => {
		renderPicker({ value: "2026-03-15" });

		expect(
			screen.queryByRole("button", { name: "Clear date" }),
		).not.toBeInTheDocument();
	});

	test("offers no clear control while empty", () => {
		renderPicker({ clearable: true });

		expect(
			screen.queryByRole("button", { name: "Clear date" }),
		).not.toBeInTheDocument();
	});
});
