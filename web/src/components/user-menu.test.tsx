import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { describe, expect, test } from "vite-plus/test";
import { denyAllAbility } from "@/auth/ability";
import { AuthType } from "@/gen/elara/auth/v1/auth_pb";
import { authenticatedContext, TestProviders } from "@/test/test-utils";
import { UserMenu } from "./user-menu";

describe("UserMenu", () => {
	test("links to the profile page", async () => {
		const ue = userEvent.setup();
		render(
			<TestProviders
				initialEntries={["/"]}
				authContext={authenticatedContext(denyAllAbility, {
					authType: AuthType.OIDC,
					user: { email: "alice@example.com", name: "Alice" },
				})}
			>
				<Routes>
					<Route path="/" element={<UserMenu />} />
					<Route path="/profile" element={<p>profile page</p>} />
				</Routes>
			</TestProviders>,
		);

		await ue.click(screen.getByText("A"));
		await ue.click(await screen.findByRole("menuitem", { name: "Profile" }));

		expect(await screen.findByText("profile page")).toBeInTheDocument();
	});
});
