import { Route } from "react-router";
import { ROUTE_PATTERNS } from "@/lib/routes";
import { NamespacesPage } from "@/pages/namespaces";
import { SchemasPage } from "@/pages/namespaces/schemas-page";

export const NamespacesRoutes = (
	<>
		<Route path="namespaces" element={<NamespacesPage />} />
		<Route path={ROUTE_PATTERNS.schemas} element={<SchemasPage />} />
	</>
);
