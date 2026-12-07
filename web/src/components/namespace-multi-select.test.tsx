import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, test, vi } from "vite-plus/test";
import { NamespaceSchema } from "@/gen/elara/namespace/v1/namespace_pb";
import { TestProviders } from "@/test/test-utils";
import { NamespaceMultiSelect } from "./namespace-multi-select";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useQuery: vi.fn() };
});

describe("NamespaceMultiSelect", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(useQuery).mockReturnValue({
			data: {
				namespaces: [
					create(NamespaceSchema, { name: "production" }),
					create(NamespaceSchema, { name: "staging" }),
				],
				pagination: { total: 2 },
			},
			isFetching: false,
		} as unknown as ReturnType<typeof useQuery>);
	});

	test("adds a namespace when picked", async () => {
		const ue = userEvent.setup();
		const onChange = vi.fn();
		render(
			<TestProviders>
				<NamespaceMultiSelect value={[]} onChange={onChange} />
			</TestProviders>,
		);

		await ue.click(screen.getByRole("button", { name: /select namespaces/i }));
		await ue.click(screen.getByRole("button", { name: "staging" }));

		expect(onChange).toHaveBeenCalledWith(["staging"]);
	});

	test("removes a selected namespace", async () => {
		const ue = userEvent.setup();
		const onChange = vi.fn();
		render(
			<TestProviders>
				<NamespaceMultiSelect
					value={["production", "staging"]}
					onChange={onChange}
				/>
			</TestProviders>,
		);

		expect(
			screen.getByRole("button", { name: /2 namespaces selected/i }),
		).toBeInTheDocument();
		await ue.click(screen.getByRole("button", { name: "Remove production" }));

		expect(onChange).toHaveBeenCalledWith(["staging"]);
	});
});
