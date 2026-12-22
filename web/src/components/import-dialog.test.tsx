import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
	afterEach,
	beforeEach,
	describe,
	expect,
	it,
	onTestFinished,
	vi,
} from "vite-plus/test";
import { ConflictResolution } from "@/gen/elara/transfer/v1/transfer_pb";
import { ImportDialog } from "./import-dialog";

type ImportRequest = { dryRun: boolean };
type SuccessCallbacks = {
	onSuccess?: (res: typeof importResponse, req: ImportRequest) => void;
};

const mockMutate = vi.fn();
// settle makes mutate() succeed synchronously. TanStack Query always runs
// the useMutation-level onSuccess, but skips mutate()'s own callbacks once
// the component has unmounted; `unmounted` simulates that.
const settle = { enabled: false, unmounted: false };

vi.mock("@connectrpc/connect-query", () => ({
	useMutation: (_schema: unknown, options?: SuccessCallbacks) => ({
		mutate: (req: ImportRequest, opts?: SuccessCallbacks) => {
			mockMutate(req, opts);
			if (!settle.enabled) return;
			options?.onSuccess?.(importResponse, req);
			if (!settle.unmounted) opts?.onSuccess?.(importResponse, req);
		},
		isPending: false,
	}),
}));

const mockQueryClient = {};
vi.mock("@tanstack/react-query", () => ({
	useQueryClient: () => mockQueryClient,
}));

const mockInvalidate = vi.fn();
const mockInvalidateAllConfigData = vi.fn();
vi.mock("@/lib/queries", () => ({
	invalidate: (...args: unknown[]) => mockInvalidate(...args),
	invalidateAllConfigData: (...args: unknown[]) =>
		mockInvalidateAllConfigData(...args),
}));

const importResponse = {
	created: 1,
	updated: 0,
	skipped: 1,
	failed: 0,
	errors: [],
};

describe("ImportDialog", () => {
	beforeEach(() => {
		class MockFileReader {
			onload: ((ev: ProgressEvent<FileReader>) => void) | null = null;
			readAsArrayBuffer = vi.fn().mockImplementation(() => {
				this.onload?.({
					target: { result: new ArrayBuffer(8) },
				} as ProgressEvent<FileReader>);
			});
		}
		vi.stubGlobal("FileReader", MockFileReader);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		vi.clearAllMocks();
	});

	it("opens and allows file selection and import", async () => {
		const user = userEvent.setup();
		render(<ImportDialog />);

		await user.click(screen.getByRole("button", { name: "Import" }));
		expect(screen.getByText("Import Configs")).toBeInTheDocument();

		const file = new File(['{"foo":"bar"}'], "config.json", {
			type: "application/json",
		});
		const input = screen.getByLabelText(/Upload file/i);

		await user.upload(input, file);

		expect(screen.getByText("Selected: config.json")).toBeInTheDocument();

		const previewBtn = screen.getByRole("button", { name: "Preview" });
		await user.click(previewBtn);

		expect(mockMutate).toHaveBeenCalledWith(
			expect.objectContaining({ dryRun: true }),
			expect.anything(),
		);

		const importBtn = screen.getByRole("button", { name: "Import" });
		await user.click(importBtn);

		expect(mockMutate).toHaveBeenCalledWith(
			expect.objectContaining({ dryRun: false }),
			expect.anything(),
		);
	});

	it("sends the chosen conflict resolution", async () => {
		const user = userEvent.setup();
		render(<ImportDialog />);

		await user.click(screen.getByRole("button", { name: "Import" }));
		await user.upload(
			screen.getByLabelText(/Upload file/i),
			new File(["{}"], "bundle.json", { type: "application/json" }),
		);
		await user.click(screen.getByRole("radio", { name: "Overwrite" }));
		await user.click(screen.getByRole("button", { name: "Preview" }));

		expect(mockMutate).toHaveBeenCalledWith(
			expect.objectContaining({ onConflict: ConflictResolution.OVERWRITE }),
			expect.anything(),
		);
	});

	it.each([
		{
			name: "preview leaves the cache alone",
			dryRun: true,
			unmounted: false,
			invalidates: false,
		},
		{
			name: "import invalidates config and namespace data",
			dryRun: false,
			unmounted: false,
			invalidates: true,
		},
		{
			name: "import invalidates even if the dialog unmounted before it settled",
			dryRun: false,
			unmounted: true,
			invalidates: true,
		},
	])("$name", async ({ dryRun, unmounted, invalidates }) => {
		settle.enabled = true;
		settle.unmounted = unmounted;
		onTestFinished(() => {
			settle.enabled = false;
			settle.unmounted = false;
		});

		const user = userEvent.setup();
		render(<ImportDialog namespace="target" />);

		await user.click(screen.getByRole("button", { name: "Import" }));
		await user.upload(
			screen.getByLabelText(/Upload file/i),
			new File(["{}"], "bundle.json", { type: "application/json" }),
		);
		await user.click(
			screen.getByRole("button", { name: dryRun ? "Preview" : "Import" }),
		);

		// invalidates=true: the expected call was made; invalidates=false: no
		// invalidation call happened at all.
		const allConfigCalls = mockInvalidateAllConfigData.mock.calls;
		expect(allConfigCalls.some(([qc]) => qc === mockQueryClient)).toBe(
			invalidates,
		);
		expect(allConfigCalls.length > 0).toBe(invalidates);
		const invalidateCalls = mockInvalidate.mock.calls;
		expect(
			invalidateCalls.some(
				([qc, key]) => qc === mockQueryClient && key === "namespaces",
			),
		).toBe(invalidates);
		expect(invalidateCalls.length > 0).toBe(invalidates);
	});
});
