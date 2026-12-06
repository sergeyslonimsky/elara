import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vite-plus/test";
import { NamespaceSelect } from "./namespace-select";

// Mock useQuery
const mockUseQuery = vi.fn();
vi.mock("@connectrpc/connect-query", () => ({
	useQuery: (...args: unknown[]) => mockUseQuery(...args),
}));

describe("NamespaceSelect", () => {
	it("renders selected value and allows selecting from list", async () => {
		const onChange = vi.fn();
		const user = userEvent.setup();

		mockUseQuery.mockReturnValue({
			data: {
				namespaces: [
					{ name: "default", configCount: 5 },
					{ name: "production", configCount: 10 },
				],
				pagination: { total: 2 },
			},
			isFetching: false,
		});

		render(<NamespaceSelect value="default" onChange={onChange} />);

		const trigger = screen.getByRole("button", { name: "default" });
		expect(trigger).toHaveTextContent("default");

		await user.click(trigger);

		const prodItem = screen.getByText("production");
		expect(prodItem).toBeInTheDocument();
		expect(screen.getByText("10 configs")).toBeInTheDocument();

		await user.click(prodItem);
		expect(onChange).toHaveBeenCalledWith("production");
	});

	it("shows empty message when no results found", async () => {
		const user = userEvent.setup();

		mockUseQuery.mockReturnValue({
			data: { namespaces: [], pagination: { total: 0 } },
			isFetching: false,
		});

		render(<NamespaceSelect value="" onChange={() => {}} />);

		await user.click(screen.getByRole("button", { name: /namespace/i }));
		expect(screen.getByText("No namespaces")).toBeInTheDocument();
	});
	it("grows the page on scroll and resets it when the search changes", async () => {
		const user = userEvent.setup();
		const lastRequest = () =>
			mockUseQuery.mock.lastCall?.[1] as {
				pagination: { limit: number };
				query?: string;
			};

		mockUseQuery.mockReturnValue({
			data: {
				namespaces: [{ name: "alpha", configCount: 1 }],
				pagination: { total: 50 },
			},
			isFetching: false,
		});

		render(<NamespaceSelect value="" onChange={() => {}} />);
		await user.click(screen.getByRole("button", { name: /namespace/i }));
		expect(lastRequest().pagination.limit).toBe(20);

		// Scrolling to the bottom of a list with more results loads a page more.
		const list = screen.getByRole("button", { name: /alpha/ }).parentElement;
		if (!list) throw new Error("namespace list not rendered");
		fireEvent.scroll(list);
		expect(lastRequest().pagination.limit).toBe(40);

		// A new (debounced) search query starts again from a single page.
		await user.type(screen.getByPlaceholderText("Search namespaces..."), "pro");
		await waitFor(() => expect(lastRequest().query).toBe("pro"));
		expect(lastRequest().pagination.limit).toBe(20);
	});
});
