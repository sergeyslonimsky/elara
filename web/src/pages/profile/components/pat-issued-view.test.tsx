import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vite-plus/test";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { TestProviders } from "@/test/test-utils";
import { buildPATEtcdctlExample, PATIssuedView } from "./pat-issued-view";

describe("buildPATEtcdctlExample", () => {
	test("logs in with the owner's email and the secret", () => {
		expect(
			buildPATEtcdctlExample("alice@example.com", "elp_x", ["production"]),
		).toBe(
			"etcdctl --endpoints=<host>:2379 --user=alice@example.com --password=elp_x get /production/ --prefix",
		);
	});

	test("uses a namespace placeholder for an unscoped PAT", () => {
		expect(buildPATEtcdctlExample("a@b.c", "elp_x", [])).toContain(
			"get /<namespace>/ --prefix",
		);
	});
});

describe("PATIssuedView", () => {
	test("shows the secret with a warning and copies it", async () => {
		const ue = userEvent.setup();
		const onDone = vi.fn();
		render(
			<TestProviders>
				<Dialog open>
					<DialogContent>
						<PATIssuedView
							name="laptop"
							secret="elp_secret"
							email="alice@example.com"
							namespaces={[]}
							onDone={onDone}
						/>
					</DialogContent>
				</Dialog>
			</TestProviders>,
		);

		expect(screen.getByRole("alert")).toHaveTextContent(/won't see it again/i);
		expect(screen.getByLabelText("Token")).toHaveValue("elp_secret");
		// The password is the secret, never the token's name.
		const description = screen.getByText(/is ready/);
		expect(description).toHaveTextContent(/the token below as the password/i);
		expect(description).not.toHaveTextContent(/laptop as/i);
		expect(
			screen.getByDisplayValue(/--password=elp_secret /),
		).toBeInTheDocument();
		expect(screen.queryByDisplayValue(/--password=laptop/)).toBeNull();

		await ue.click(screen.getByRole("button", { name: "Copy token" }));
		expect(await navigator.clipboard.readText()).toBe("elp_secret");

		await ue.click(screen.getByRole("button", { name: "Done" }));
		expect(onDone).toHaveBeenCalledOnce();
	});
});
