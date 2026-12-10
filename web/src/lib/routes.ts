/**
 * URL builders and parsers for every route that carries a namespace or a
 * config path.
 *
 * A namespace name may hold almost any character (`?`, `#`, `%`, spaces,
 * Unicode, upper case; see docs/adr/0005-namespace-names-follow-etcd-keys.md),
 * and a config path is a "/"-separated list of segments that may hold the same
 * characters. Never interpolate either into a URL by hand: use these
 * builders, which encode the namespace as a single URL segment and the config
 * path segment by segment.
 *
 * On the reading side, use {@link useNamespaceRoute} rather than `useParams`:
 * react-router decodes the URL once (correct) but then turns every literal
 * `%2F` inside a parameter into `/`, so a namespace named `a%2Fb` would come
 * back as `a/b`.
 */

import { useLocation, useParams } from "react-router";

/**
 * Route patterns, relative to the app layout. The namespace is always the
 * second URL segment, the config path (if any) is the splat after it.
 */
export const ROUTE_PATTERNS = {
	browse: "browse/:namespace/*",
	config: "config/:namespace/*",
	newConfig: "config-new/:namespace/*",
	editConfig: "config-edit/:namespace/*",
	schemas: "namespaces/:name/schemas",
} as const satisfies Record<string, string>;

/** Encodes a namespace name as exactly one URL path segment. */
export function encodeNamespace(namespace: string): string {
	return encodeURIComponent(namespace);
}

/**
 * Encodes a config path ("/a/b.json") for use after the namespace segment.
 * Each "/"-separated segment is encoded on its own, so the separators survive
 * and nothing inside a segment can be read as one. The root path ("" or "/")
 * yields "", any other path yields a string starting with "/".
 */
export function encodeConfigPath(path: string | undefined): string {
	if (!path || path === "/") return "";
	const absolute = path.startsWith("/") ? path : `/${path}`;
	return absolute.split("/").map(encodeURIComponent).join("/");
}

/** The browse page: namespace list, or a directory inside a namespace. */
export function browsePath(namespace?: string, dir?: string): string {
	if (!namespace) return "/browse";
	return `/browse/${encodeNamespace(namespace)}${encodeConfigPath(dir)}`;
}

/** The config details page. */
export function configPath(namespace: string, path: string): string {
	return `/config/${encodeNamespace(namespace)}${encodeConfigPath(path)}`;
}

/** The "new config" form, creating a config inside `dir` (default: root). */
export function newConfigPath(namespace: string, dir?: string): string {
	return `/config-new/${encodeNamespace(namespace)}${encodeConfigPath(dir)}`;
}

/** The "edit config" form. */
export function editConfigPath(namespace: string, path: string): string {
	return `/config-edit/${encodeNamespace(namespace)}${encodeConfigPath(path)}`;
}

/** The schemas page of a namespace. */
export function schemasPath(namespace: string): string {
	return `/namespaces/${encodeNamespace(namespace)}/schemas`;
}

/** Parent directory of a config path; "/" for a root config. */
export function parentPathOf(path: string): string {
	return path.split("/").slice(0, -1).join("/") || "/";
}

/** The browse page of the directory holding the config at `path`. */
export function parentBrowsePath(namespace: string, path: string): string {
	return browsePath(namespace, parentPathOf(path));
}

export interface NamespaceLocation {
	namespace: string;
	/** The splat after the namespace, without a leading "/". */
	splat: string;
}

/**
 * Reads the namespace (second segment) and the splat (everything after it)
 * from a raw, still-encoded pathname, decoding each segment exactly once.
 * Returns null when the pathname has no namespace segment or a segment is not
 * valid percent-encoding.
 */
export function parseNamespaceLocation(
	pathname: string,
): NamespaceLocation | null {
	const segments = pathname.split("/");
	if (segments.length < 3 || segments[2] === "") return null;
	try {
		return {
			namespace: decodeURIComponent(segments[2]),
			splat: segments.slice(3).map(decodeURIComponent).join("/"),
		};
	} catch {
		return null;
	}
}

// What react-router reports for a decoded parameter value: it turns every
// literal "%2F" into "/". Used to check that the raw parse and the router
// agree on which URL part each value came from.
function asRouterParam(value: string): string {
	return value.replace(/%2F/g, "/");
}

/**
 * Exact namespace and splat of the current route. `param` names the route
 * parameter that holds the namespace (`namespace`, or `name` on the schemas
 * page). `namespace` is undefined when the current route has none.
 */
export function useNamespaceRoute(param: "namespace" | "name" = "namespace"): {
	namespace: string | undefined;
	splat: string;
} {
	const params = useParams();
	const { pathname } = useLocation();
	const routerNamespace = params[param];
	const routerSplat = params["*"] ?? "";
	if (routerNamespace === undefined) {
		return { namespace: undefined, splat: routerSplat };
	}

	const raw = parseNamespaceLocation(pathname);
	if (raw === null || asRouterParam(raw.namespace) !== routerNamespace) {
		return { namespace: routerNamespace, splat: routerSplat };
	}
	const splat =
		asRouterParam(raw.splat) === routerSplat ? raw.splat : routerSplat;
	return { namespace: raw.namespace, splat };
}
