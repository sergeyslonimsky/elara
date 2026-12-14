import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vite-plus/test";
import { Calendar } from "./calendar";

describe("Calendar", () => {
	it("renders the month grid with the selected day", () => {
		const { container } = render(
			<Calendar
				mode="single"
				selected={new Date(2026, 2, 15)}
				defaultMonth={new Date(2026, 2, 1)}
			/>,
		);

		expect(container.querySelector('[data-slot="calendar"]')).not.toBeNull();
		expect(screen.getByRole("grid")).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: /March 15th, 2026, selected/ }),
		).toBeInTheDocument();
	});

	it("reports the clicked day", async () => {
		const user = userEvent.setup();
		const onSelect = vi.fn();
		render(
			<Calendar
				mode="single"
				defaultMonth={new Date(2026, 2, 1)}
				onSelect={onSelect}
			/>,
		);

		await user.click(screen.getByRole("button", { name: /March 3rd, 2026/ }));

		expect(onSelect).toHaveBeenCalled();
		expect(onSelect.mock.calls[0][0]).toEqual(new Date(2026, 2, 3));
	});
});
