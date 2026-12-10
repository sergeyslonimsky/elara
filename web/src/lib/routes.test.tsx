import { render, screen } from "@testing-library/react";
import { isValidElement, type ReactElement } from "react";
import {
	createRoutesFromElements,
	MemoryRouter,
	matchRoutes,
	Route,
	Routes,
} from "react-router";
import { describe, expect, it } from "vite-plus/test";
import { BrowseRoutes } from "@/routes/browse-routes";
import { ConfigRoutes } from "@/routes/config-routes";
import { NamespacesRoutes } from "@/routes/namespaces-routes";
import {
	browsePath,
	configPath,
	editConfigPath,
	encodeConfigPath,
	newConfigPath,
	parseNamespaceLocation,
	schemasPath,
	useNamespaceRoute,
} from "./routes";

// Namespace names the ADR allows that a raw template string would break.
const namespaces = [
	"default",
	"a?b",
	"a#b",
	"a%20b",
	"100%",
	"a%2Fb",
	"my app",
	"ünï",
	"MyApp",
	"new",
	"Edit",
	"a&b=c",
	"config-new",
	"*x",
];

// Config paths whose segments carry the same characters.
const paths = [
	"/app.json",
	"/dir/app.json",
	"/a?b/c#d.json",
	"/100%/a%20b",
	"/x%2Fy/z",
	"/my dir/ünï.yaml",
	"/new/edit",
];

// The real route table, as App mounts it under the layout.
const routes = createRoutesFromElements(
	<Route path="/">
		{BrowseRoutes}
		{ConfigRoutes}
		{NamespacesRoutes}
	</Route>,
);

// Matches `url` against the real route table and returns the leaf route's
// element plus what the page reads: the router params and the exact values
// from the raw URL.
function resolve(url: string) {
	const matches = matchRoutes(routes, url);
	const leaf = matches?.at(-1);
	if (!leaf) throw new Error(`no route matches ${url}`);
	const element = leaf.route.element;
	if (!isValidElement(element)) throw new Error(`no element for ${url}`);
	return {
		element,
		params: leaf.params,
		parsed: parseNamespaceLocation(url),
	};
}

function elementName(element: ReactElement): string {
	return typeof element.type === "function" ? element.type.name : "";
}

function modeOf(element: ReactElement): unknown {
	const props: unknown = element.props;
	return typeof props === "object" && props !== null && "mode" in props
		? props.mode
		: undefined;
}

// What react-router itself reports for a parameter: it turns a literal "%2F"
// into "/" (the reason useNamespaceRoute exists).
function unslash(s: string): string {
	return s.replace(/%2F/g, "/");
}

describe("route builders", () => {
	it.each([
		["browse root", browsePath(), "/browse"],
		["browse namespace", browsePath("a?b"), "/browse/a%3Fb"],
		["browse root dir", browsePath("ns", "/"), "/browse/ns"],
		["browse dir", browsePath("my app", "/a#b/c"), "/browse/my%20app/a%23b/c"],
		[
			"config",
			configPath("100%", "/a%20b.json"),
			"/config/100%25/a%2520b.json",
		],
		["new at root", newConfigPath("new"), "/config-new/new"],
		[
			"new in dir",
			newConfigPath("\u00fc\u00f1\u00ef", "/d"),
			"/config-new/%C3%BC%C3%B1%C3%AF/d",
		],
		["edit", editConfigPath("Edit", "/x?.json"), "/config-edit/Edit/x%3F.json"],
		["schemas", schemasPath("a#b"), "/namespaces/a%23b/schemas"],
	])("%s", (_name, url, want) => {
		expect(url).toBe(want);
	});

	it("encodes a path without a leading slash as absolute", () => {
		expect(encodeConfigPath("a/b")).toBe("/a/b");
		expect(encodeConfigPath("")).toBe("");
	});
});

describe("route builders round-trip through the real routes", () => {
	for (const namespace of namespaces) {
		it(`browse and schemas for namespace ${JSON.stringify(namespace)}`, () => {
			const browse = resolve(browsePath(namespace));
			expect(elementName(browse.element)).toBe("BrowsePage");
			expect(browse.parsed).toEqual({ namespace, splat: "" });

			const schemas = resolve(schemasPath(namespace));
			expect(elementName(schemas.element)).toBe("SchemasPage");
			expect(schemas.parsed?.namespace).toBe(namespace);
		});

		for (const path of paths) {
			const splat = path.slice(1);

			it(`config pages for ${JSON.stringify(namespace)} ${JSON.stringify(path)}`, () => {
				const browse = resolve(browsePath(namespace, path));
				expect(elementName(browse.element)).toBe("BrowsePage");
				expect(browse.parsed).toEqual({ namespace, splat });

				const view = resolve(configPath(namespace, path));
				expect(elementName(view.element)).toBe("ConfigPage");
				expect(view.parsed).toEqual({ namespace, splat });

				const edit = resolve(editConfigPath(namespace, path));
				expect(elementName(edit.element)).toBe("ConfigFormPage");
				expect(modeOf(edit.element)).toBe("edit");
				expect(edit.parsed).toEqual({ namespace, splat });

				const create = resolve(newConfigPath(namespace, path));
				expect(elementName(create.element)).toBe("ConfigFormPage");
				expect(modeOf(create.element)).toBe("new");
				expect(create.parsed).toEqual({ namespace, splat });

				// The router itself agrees, up to its "%2F" handling.
				expect(view.params.namespace).toBe(unslash(namespace));
				expect(view.params["*"]).toBe(unslash(splat));
			});
		}
	}

	it.each([
		"/config/new/x",
		"/config/New/x",
		"/config/edit/x",
		"/config/Edit/x",
	])("%s opens the viewer, not the form", (url) => {
		const { element, parsed } = resolve(url);
		expect(elementName(element)).toBe("ConfigPage");
		expect(parsed).toEqual({ namespace: url.split("/")[2], splat: "x" });
	});

	it("does not parse a malformed percent-encoding", () => {
		expect(parseNamespaceLocation("/browse/100%/x")).toBeNull();
		expect(parseNamespaceLocation("/browse")).toBeNull();
	});
});

function Probe() {
	const { namespace, splat } = useNamespaceRoute();
	return (
		<output aria-label="route">{`${namespace ?? "<none>"}|${splat}`}</output>
	);
}

function SchemasProbe() {
	const { namespace, splat } = useNamespaceRoute("name");
	return (
		<output aria-label="route">{`${namespace ?? "<none>"}|${splat}`}</output>
	);
}

function renderAt(url: string) {
	return render(
		<MemoryRouter initialEntries={[url]}>
			<Routes>
				<Route path="browse" element={<Probe />} />
				<Route path="browse/:namespace/*" element={<Probe />} />
				<Route path="config/:namespace/*" element={<Probe />} />
				<Route path="namespaces/:name/schemas" element={<SchemasProbe />} />
			</Routes>
		</MemoryRouter>,
	);
}

describe("useNamespaceRoute", () => {
	it.each([
		["a%2Fb", "x%2Fy/z.json"],
		["100%", "a%20b/c?d#e"],
		["my app", ""],
		["ünï", "dir/"],
	])("reads namespace %j and splat %j exactly", (namespace, splat) => {
		renderAt(configPath(namespace, `/${splat}`));
		expect(screen.getByRole("status", { name: "route" })).toHaveTextContent(
			`${namespace}|${splat}`,
			{ normalizeWhitespace: false },
		);
	});

	it("reports no namespace on the namespace list", () => {
		renderAt(browsePath());
		expect(screen.getByRole("status", { name: "route" })).toHaveTextContent(
			"<none>|",
		);
	});

	it("reads the schemas page namespace from its own parameter", () => {
		renderAt(schemasPath("a%2Fb?"));
		expect(screen.getByRole("status", { name: "route" })).toHaveTextContent(
			"a%2Fb?|",
		);
	});

	it("falls back to the router for a URL typed with a bare %", () => {
		renderAt("/browse/ns/100%");
		expect(screen.getByRole("status", { name: "route" })).toHaveTextContent(
			"ns|100%",
		);
	});
});
