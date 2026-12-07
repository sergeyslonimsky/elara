import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vite-plus/test";
import { TestProviders } from "@/test/test-utils";
import { CopyField } from "./copy-field";

describe("CopyField", () => {
	test("shows the value read-only and copies it", async () => {
		const ue = userEvent.setup();
		render(
			<TestProviders>
				<CopyField id="cf" label="Secret" value="s3cr3t" />
			</TestProviders>,
		);

		const input = screen.getByLabelText("Secret");
		expect(input).toHaveValue("s3cr3t");
		expect(input).toHaveAttribute("readonly");

		await ue.click(screen.getByRole("button", { name: "Copy secret" }));
		expect(await navigator.clipboard.readText()).toBe("s3cr3t");
	});

	test("renders a textarea when multiline", () => {
		render(
			<TestProviders>
				<CopyField id="cf" label="Example" value="a b c" multiline />
			</TestProviders>,
		);

		expect(screen.getByRole("textbox", { name: "Example" }).tagName).toBe(
			"TEXTAREA",
		);
	});
});
