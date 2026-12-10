import { Route } from "react-router";
import { ROUTE_PATTERNS } from "@/lib/routes";
import { BrowsePage } from "@/pages/browse";

export const BrowseRoutes = (
	<>
		<Route path="browse" element={<BrowsePage />} />
		<Route path={ROUTE_PATTERNS.browse} element={<BrowsePage />} />
	</>
);
