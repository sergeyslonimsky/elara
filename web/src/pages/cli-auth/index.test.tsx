import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { useMutation } from "@connectrpc/connect-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { buildAbility } from "@/auth/ability";
import { CreateCLIAuthCodeResponseSchema } from "@/gen/elara/profile/v1/profile_service_pb";
import { authenticatedContext, TestProviders } from "@/test/test-utils";
import { leaveTo } from "./cli-auth-request";
import { CLIAuthPage } from "./index";

vi.mock("@connectrpc/connect-query", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, useMutation: vi.fn() };
});

vi.mock("./cli-auth-request", async (importOriginal) => {
	const actual = await importOriginal<Record<string, unknown>>();
	return { ...actual, leaveTo: vi.fn() };
});

const CHALLENGE = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM";
const STATE = "xyz_123";
const REDIRECT = "http://127.0.0.1:53111/callback";

const mutateAsync = vi.fn();

function cliUrl(overrides: Record<string, string | null> = {}) {
	const values: Record<string, string | null> = {
		challenge: CHALLENGE,
		state: STATE,
		redirect_uri: REDIRECT,
		...overrides,
	};
	const p = new URLSearchParams();
	for (const [k, v] of Object.entries(values)) {
		if (v !== null) {
			p.set(k, v);
		}
	}
	return `/auth/cli?${p.toString()}`;
}

function renderPage(url = cliUrl()) {
	return render(
		<TestProviders
			initialEntries={[url]}
			authContext={authenticatedContext(buildAbility([]), {
				user: { name: "Ada Lovelace", email: "ada@example.com" },
			})}
		>
			<CLIAuthPage />
		</TestProviders>,
	);
}

describe("CLIAuthPage", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		mutateAsync.mockResolvedValue(
			create(CreateCLIAuthCodeResponseSchema, { code: "the-code" }),
		);
		vi.mocked(useMutation).mockImplementation((() => ({
			mutateAsync,
			isPending: false,
		})) as unknown as typeof useMutation);
	});

	it("asks to act as the signed-in user and shows the listener", () => {
		renderPage();
		expect(
			screen.getByText("Ada Lovelace (ada@example.com)"),
		).toBeInTheDocument();
		expect(screen.getByText("127.0.0.1:53111")).toBeInTheDocument();
		expect(screen.getByText(/lasts 30 days/)).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Approve" })).toBeEnabled();
		expect(screen.getByRole("button", { name: "Deny" })).toBeEnabled();
	});

	it("approve creates a code and redirects to the CLI with code and state", async () => {
		const ue = userEvent.setup();
		renderPage();

		await ue.click(screen.getByRole("button", { name: "Approve" }));

		expect(mutateAsync).toHaveBeenCalledWith({
			codeChallenge: CHALLENGE,
			redirectUri: REDIRECT,
		});
		expect(leaveTo).toHaveBeenCalledTimes(1);
		const target = new URL(vi.mocked(leaveTo).mock.calls[0][0]);
		expect(`${target.origin}${target.pathname}`).toBe(REDIRECT);
		expect(target.searchParams.get("code")).toBe("the-code");
		expect(target.searchParams.get("state")).toBe(STATE);
		expect(
			await screen.findByText(/return to your terminal/),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Approve" }),
		).not.toBeInTheDocument();
	});

	it("deny redirects with access_denied and state without calling the server", async () => {
		const ue = userEvent.setup();
		renderPage();

		await ue.click(screen.getByRole("button", { name: "Deny" }));

		expect(mutateAsync).not.toHaveBeenCalled();
		expect(leaveTo).toHaveBeenCalledWith(
			`${REDIRECT}?error=access_denied&state=${STATE}`,
		);
		expect(
			await screen.findByText(/return to your terminal/),
		).toBeInTheDocument();
	});

	it("shows the RPC error and does not redirect", async () => {
		mutateAsync.mockRejectedValue(
			new ConnectError("redirect_uri not allowed", Code.InvalidArgument),
		);
		const ue = userEvent.setup();
		renderPage();

		await ue.click(screen.getByRole("button", { name: "Approve" }));

		expect(await screen.findByRole("alert")).toHaveTextContent(
			/redirect_uri not allowed/,
		);
		expect(leaveTo).not.toHaveBeenCalled();
	});

	it("disables both buttons while the request is pending", () => {
		vi.mocked(useMutation).mockImplementation((() => ({
			mutateAsync,
			isPending: true,
		})) as unknown as typeof useMutation);
		renderPage();

		expect(screen.getByRole("button", { name: "Approving..." })).toBeDisabled();
		expect(screen.getByRole("button", { name: "Deny" })).toBeDisabled();
	});

	it.each([
		["missing challenge", { challenge: null }],
		["invalid challenge", { challenge: "short" }],
		["missing state", { state: null }],
		["invalid state", { state: "has space" }],
		["missing redirect_uri", { redirect_uri: null }],
		[
			"non-loopback redirect",
			{ redirect_uri: "http://evil.com:53111/callback" },
		],
		["https remote redirect", { redirect_uri: "https://evil.com/callback" }],
		["wrong redirect path", { redirect_uri: "http://127.0.0.1:53111/steal" }],
	])("shows an error and no actions for %s", (_name, overrides) => {
		renderPage(cliUrl(overrides));

		expect(screen.getByText(/missing or invalid/)).toBeInTheDocument();
		expect(screen.queryByRole("button")).not.toBeInTheDocument();
		expect(mutateAsync).not.toHaveBeenCalled();
		expect(leaveTo).not.toHaveBeenCalled();
	});
});
