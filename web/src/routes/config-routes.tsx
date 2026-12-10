import { Route } from "react-router";
import { ROUTE_PATTERNS } from "@/lib/routes";
import { ConfigPage } from "@/pages/config";
import { ConfigFormPage } from "@/pages/config/form";

// The form routes live outside the "/config/:namespace" position: react-router
// matches static segments case-insensitively, so "config/new/:namespace" next
// to "config/:namespace" would open the form for namespaces named "new" or
// "Edit".
export const ConfigRoutes = (
	<>
		<Route path={ROUTE_PATTERNS.config} element={<ConfigPage />} />
		<Route
			path={ROUTE_PATTERNS.newConfig}
			element={<ConfigFormPage mode="new" />}
		/>
		<Route
			path={ROUTE_PATTERNS.editConfig}
			element={<ConfigFormPage mode="edit" />}
		/>
	</>
);
