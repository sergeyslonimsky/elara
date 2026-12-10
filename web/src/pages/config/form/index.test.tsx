import { create } from "@bufbuild/protobuf";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ChangeEvent } from "react";
import { Link, Route, Routes } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { buildAbility } from "@/auth/ability";
import {
	PermissionAction,
	PermissionAssignmentSchema,
	PermissionObject,
} from "@/gen/elara/common/v1/permission_pb";
import { ConfigSchema, Format } from "@/gen/elara/config/v1/config_pb";
import {
	createConfig,
	getConfig,
	updateConfig,
} from "@/gen/elara/config/v1/config_service-ConfigService_connectquery";
import {
	type GetConfigResponse,
	GetConfigResponseSchema,
} from "@/gen/elara/config/v1/config_service_pb";
import {
	editConfigPath,
	newConfigPath,
	ROUTE_PATTERNS,
	useNamespaceRoute,
} from "@/lib/routes";
import { authenticatedContext, TestProviders } from "@/test/test-utils";
import { ConfigFormPage } from "./index";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return {
		...actual,
		useQuery: vi.fn(),
		useMutation: vi.fn(),
	};
});

// Monaco cannot run in happy-dom; a textarea stands in for the editor so the
// content field is observable and editable like any other form control.
vi.mock("@monaco-editor/react", () => ({
	default: ({
		value,
		onChange,
		options,
	}: {
		value: string;
		onChange?: (v: string | undefined) => void;
		options?: { readOnly?: boolean };
	}) => (
		<textarea
			aria-label="Config content"
			value={value}
			readOnly={options?.readOnly}
			onChange={(e: ChangeEvent<HTMLTextAreaElement>) =>
				onChange?.(e.target.value)
			}
		/>
	),
}));

type UseQueryResult = ReturnType<typeof useQuery>;
type UseMutationResult = ReturnType<typeof useMutation>;

// Server state keyed by `${namespace}:${path}`; tests mutate it to simulate
// a refetch returning newer data.
let serverConfigs: Record<string, GetConfigResponse> = {};
let mutateCalls: { method: unknown; vars: unknown }[] = [];

function configResponse(opts: {
	namespace: string;
	path: string;
	content: string;
	metadata?: Record<string, string>;
}): GetConfigResponse {
	return create(GetConfigResponseSchema, {
		config: create(ConfigSchema, {
			namespace: opts.namespace,
			path: opts.path,
			content: opts.content,
			format: Format.JSON,
			version: 3n,
			metadata: opts.metadata ?? {},
		}),
	});
}

const writeAll = authenticatedContext(
	buildAbility([
		create(PermissionAssignmentSchema, {
			object: PermissionObject.NAMESPACE,
			action: PermissionAction.WRITE,
			domain: "*",
		}),
	]),
);

// Stands in for the config and browse pages after a save, showing what they
// would read from the URL.
function RouteProbe({ label }: Readonly<{ label: string }>) {
	const { namespace, splat } = useNamespaceRoute();
	return (
		<p>
			{label}: {namespace}|/{splat}
		</p>
	);
}

function renderForm(initialPath: string) {
	return render(
		<TestProviders initialEntries={[initialPath]} authContext={writeAll}>
			<nav>
				<Link to={editConfigPath("default", "/app/a.json")}>Edit A</Link>
				<Link to={editConfigPath("default", "/app/b.json")}>Edit B</Link>
				<Link to={editConfigPath("staging", "/app/a.json")}>
					Edit staging A
				</Link>
				<Link to={newConfigPath("default", "/app")}>New</Link>
			</nav>
			<Routes>
				<Route
					path={ROUTE_PATTERNS.newConfig}
					element={<ConfigFormPage mode="new" />}
				/>
				<Route
					path={ROUTE_PATTERNS.editConfig}
					element={<ConfigFormPage mode="edit" />}
				/>
				<Route
					path={ROUTE_PATTERNS.config}
					element={<RouteProbe label="Config view" />}
				/>
				<Route
					path={ROUTE_PATTERNS.browse}
					element={<RouteProbe label="Browse view" />}
				/>
			</Routes>
		</TestProviders>,
	);
}

const filenameInput = () =>
	screen.getByPlaceholderText<HTMLInputElement>("config.json");
const contentInput = () =>
	screen.findByRole<HTMLTextAreaElement>("textbox", {
		name: "Config content",
	});

describe("ConfigFormPage", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		mutateCalls = [];
		serverConfigs = {
			"default:/app/a.json": configResponse({
				namespace: "default",
				path: "/app/a.json",
				content: '{"a":1}',
				metadata: { owner: "team-a" },
			}),
			"default:/app/b.json": configResponse({
				namespace: "default",
				path: "/app/b.json",
				content: '{"b":2}',
				metadata: { owner: "team-b" },
			}),
			"staging:/app/a.json": configResponse({
				namespace: "staging",
				path: "/app/a.json",
				content: '{"staging":true}',
			}),
		};

		vi.mocked(useQuery).mockImplementation(((
			method: unknown,
			input?: { namespace: string; path: string },
		) => {
			const data =
				method === getConfig && input
					? serverConfigs[`${input.namespace}:${input.path}`]
					: undefined;
			return {
				data,
				isLoading: false,
				error: null,
			} as unknown as UseQueryResult;
		}) as unknown as typeof useQuery);

		// mutate records the call and resolves successfully right away so the
		// page's onSuccess (toast + navigate) runs.
		vi.mocked(useMutation).mockImplementation(
			((method: unknown, opts?: { onSuccess?: () => void }) =>
				({
					mutate: (vars: unknown) => {
						mutateCalls.push({ method, vars });
						opts?.onSuccess?.();
					},
					mutateAsync: vi.fn(),
					isPending: false,
				}) as unknown as UseMutationResult) as unknown as typeof useMutation,
		);
	});

	it("fills the fields from the fetched config on the edit route", async () => {
		renderForm("/config-edit/default/app/a.json");

		expect(
			screen.getByRole("heading", { name: "Edit Config" }),
		).toBeInTheDocument();
		expect(filenameInput()).toHaveValue("a.json");
		expect(await contentInput()).toHaveValue('{"a":1}');
		expect(screen.getByText(/team-a/)).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Save Changes" })).toBeEnabled();
	});

	it("keeps user edits when the same config is refetched", async () => {
		const user = userEvent.setup();
		renderForm("/config-edit/default/app/a.json");

		const editor = await contentInput();
		await user.clear(editor);
		await user.type(editor, "edited");

		// A background refetch now returns newer server data for the same
		// route; the next render (triggered by further typing) sees it.
		serverConfigs["default:/app/a.json"] = configResponse({
			namespace: "default",
			path: "/app/a.json",
			content: '{"a":"from server"}',
			metadata: { owner: "someone-else" },
		});
		await user.type(editor, " more");

		expect(editor).toHaveValue("edited more");
		expect(screen.getByText(/team-a/)).toBeInTheDocument();
		expect(screen.queryByText(/someone-else/)).not.toBeInTheDocument();
	});

	it("refills the fields when navigating to another config path", async () => {
		const user = userEvent.setup();
		renderForm("/config-edit/default/app/a.json");

		const editor = await contentInput();
		await user.clear(editor);
		await user.type(editor, "unsaved");

		await user.click(screen.getByRole("link", { name: "Edit B" }));

		expect(filenameInput()).toHaveValue("b.json");
		expect(await contentInput()).toHaveValue('{"b":2}');
		expect(screen.getByText(/team-b/)).toBeInTheDocument();
		expect(screen.queryByText(/team-a/)).not.toBeInTheDocument();
	});

	it("refills the fields when navigating to the same path in another namespace", async () => {
		const user = userEvent.setup();
		renderForm("/config-edit/default/app/a.json");
		expect(await contentInput()).toHaveValue('{"a":1}');

		await user.click(screen.getByRole("link", { name: "Edit staging A" }));

		expect(filenameInput()).toHaveValue("a.json");
		expect(await contentInput()).toHaveValue('{"staging":true}');
		expect(screen.getByText("No metadata added")).toBeInTheDocument();
	});

	it("starts empty on the new-config route", async () => {
		renderForm("/config-new/default/app");

		expect(
			screen.getByRole("heading", { name: "New Config" }),
		).toBeInTheDocument();
		expect(filenameInput()).toHaveValue("");
		expect(await contentInput()).toHaveValue("");
		expect(screen.getByText("No metadata added")).toBeInTheDocument();
		expect(screen.getByText("Path: /app/")).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Create Config" }),
		).toBeDisabled();
	});

	it("starts empty on the new-config route when coming from an edit route", async () => {
		const user = userEvent.setup();
		renderForm("/config-edit/default/app/a.json");
		expect(await contentInput()).toHaveValue('{"a":1}');

		await user.click(screen.getByRole("link", { name: "New" }));

		expect(
			screen.getByRole("heading", { name: "New Config" }),
		).toBeInTheDocument();
		expect(filenameInput()).toHaveValue("");
		expect(await contentInput()).toHaveValue("");
		expect(screen.getByText("No metadata added")).toBeInTheDocument();
	});

	it("re-seeds from the server when returning to an edit route via the new route", async () => {
		const user = userEvent.setup();
		renderForm("/config-edit/default/app/a.json");

		const editor = await contentInput();
		await user.clear(editor);
		await user.type(editor, "unsaved");

		await user.click(screen.getByRole("link", { name: "New" }));
		expect(
			screen.getByRole("heading", { name: "New Config" }),
		).toBeInTheDocument();

		await user.click(screen.getByRole("link", { name: "Edit A" }));
		expect(await contentInput()).toHaveValue('{"a":1}');
	});

	it("saves the edited content with the loaded version and returns to the config", async () => {
		const user = userEvent.setup();
		renderForm("/config-edit/default/app/a.json");

		const editor = await contentInput();
		await user.clear(editor);
		await user.type(editor, "edited");
		await user.click(screen.getByRole("button", { name: "Save Changes" }));

		expect(mutateCalls).toEqual([
			{
				method: updateConfig,
				vars: expect.objectContaining({
					namespace: "default",
					path: "/app/a.json",
					content: "edited",
					format: Format.JSON,
					version: 3n,
					metadata: { owner: "team-a" },
				}),
			},
		]);
		expect(
			await screen.findByText("Config view: default|/app/a.json"),
		).toBeInTheDocument();
	});

	it("creates a config under the parent path and returns to the browser", async () => {
		const user = userEvent.setup();
		renderForm("/config-new/default/app");

		await user.type(filenameInput(), "c.json");
		await user.type(await contentInput(), "x");
		expect(screen.getByText("Path: /app/c.json")).toBeInTheDocument();
		await user.click(screen.getByRole("button", { name: "Create Config" }));

		expect(mutateCalls).toEqual([
			{
				method: createConfig,
				vars: expect.objectContaining({
					namespace: "default",
					path: "/app/c.json",
					content: "x",
				}),
			},
		]);
		expect(
			await screen.findByText("Browse view: default|/app"),
		).toBeInTheDocument();
	});

	it("round-trips a namespace and path with URL-special characters", async () => {
		const user = userEvent.setup();
		const namespace = "a?b#c %2F 100%";
		const path = "/dir ?x/#y%20.json";
		serverConfigs[`${namespace}:${path}`] = configResponse({
			namespace,
			path,
			content: "{}",
		});
		renderForm(editConfigPath(namespace, path));

		expect(filenameInput()).toHaveValue("#y%20.json");
		expect(await contentInput()).toHaveValue("{}");
		await user.click(screen.getByRole("button", { name: "Save Changes" }));

		expect(mutateCalls).toEqual([
			{
				method: updateConfig,
				vars: expect.objectContaining({ namespace, path }),
			},
		]);
		expect(
			await screen.findByText(`Config view: ${namespace}|${path}`),
		).toBeInTheDocument();
	});

	it("creates a config in a namespace named like a route keyword", async () => {
		const user = userEvent.setup();
		renderForm(newConfigPath("Edit", "/new"));

		expect(
			screen.getByRole("heading", { name: "New Config" }),
		).toBeInTheDocument();
		await user.type(filenameInput(), "c.json");
		await user.type(await contentInput(), "x");
		await user.click(screen.getByRole("button", { name: "Create Config" }));

		expect(mutateCalls).toEqual([
			{
				method: createConfig,
				vars: expect.objectContaining({
					namespace: "Edit",
					path: "/new/c.json",
				}),
			},
		]);
		expect(
			await screen.findByText("Browse view: Edit|/new"),
		).toBeInTheDocument();
	});
});
