import { ConnectError } from "@connectrpc/connect";
import { useMutation } from "@connectrpc/connect-query";
import { CheckCircle2, Terminal } from "lucide-react";
import { useCallback, useMemo, useState } from "react";
import { useSearchParams } from "react-router";
import { useAuth } from "@/components/auth-provider";
import { ErrorCard } from "@/components/error-card";
import { Button } from "@/components/ui/button";
import {
	Card,
	CardContent,
	CardDescription,
	CardFooter,
	CardHeader,
	CardTitle,
} from "@/components/ui/card";
import { createCLIAuthCode } from "@/gen/elara/profile/v1/profile_service-ProfileService_connectquery";
import {
	buildApproveRedirect,
	buildDenyRedirect,
	type CLIAuthRequest,
	leaveTo,
	parseCLIAuthRequest,
} from "./cli-auth-request";

type ConsentStatus =
	| { kind: "idle" }
	| { kind: "error"; message: string }
	| { kind: "done"; approved: boolean };

function PageFrame({ children }: Readonly<{ children: React.ReactNode }>) {
	return (
		<main className="flex min-h-screen items-center justify-center bg-muted/40 p-4">
			<div className="w-full max-w-md">{children}</div>
		</main>
	);
}

export function CLIAuthPage() {
	const [searchParams] = useSearchParams();
	const parsed = useMemo(
		() => parseCLIAuthRequest(searchParams),
		[searchParams],
	);

	if (!parsed.ok) {
		return (
			<PageFrame>
				<ErrorCard message={parsed.error} />
			</PageFrame>
		);
	}

	return (
		<PageFrame>
			<CLIConsent request={parsed.request} />
		</PageFrame>
	);
}

function CLIConsent({ request }: Readonly<{ request: CLIAuthRequest }>) {
	const { state } = useAuth();
	const mutation = useMutation(createCLIAuthCode);
	const { mutateAsync } = mutation;
	const [status, setStatus] = useState<ConsentStatus>({ kind: "idle" });

	const user = state.status === "authenticated" ? state.user : null;
	const who = user
		? user.name && user.name !== user.email
			? `${user.name} (${user.email})`
			: user.email
		: "you";

	const onApprove = useCallback(async () => {
		setStatus({ kind: "idle" });
		try {
			const response = await mutateAsync({
				codeChallenge: request.challenge,
				redirectUri: request.redirectUri,
			});
			setStatus({ kind: "done", approved: true });
			leaveTo(buildApproveRedirect(request, response.code));
		} catch (err) {
			setStatus({
				kind: "error",
				message:
					ConnectError.from(err).message || "Failed to authorize the CLI",
			});
		}
	}, [mutateAsync, request]);

	const onDeny = useCallback(() => {
		setStatus({ kind: "done", approved: false });
		leaveTo(buildDenyRedirect(request));
	}, [request]);

	if (status.kind === "done") {
		return (
			<Card>
				<CardHeader className="items-center text-center">
					<CheckCircle2
						className="mx-auto h-8 w-8 text-primary"
						aria-hidden="true"
					/>
					<CardTitle>
						{status.approved ? "CLI login approved" : "CLI login denied"}
					</CardTitle>
					<CardDescription>
						You can return to your terminal and close this tab.
					</CardDescription>
				</CardHeader>
			</Card>
		);
	}

	const pending = mutation.isPending;

	return (
		<Card>
			<CardHeader>
				<CardTitle className="flex items-center gap-2">
					<Terminal className="h-5 w-5" aria-hidden="true" />
					Authorize the elara CLI
				</CardTitle>
				<CardDescription>
					Allow the elara CLI on this machine to act as{" "}
					<span className="font-medium text-foreground">{who}</span>?
				</CardDescription>
			</CardHeader>
			<CardContent className="space-y-3 text-sm text-muted-foreground">
				<p>
					Approving creates a CLI session that lasts 30 days. It appears under
					Sessions in your profile, where you can revoke it at any time.
				</p>
				<p>
					The CLI is waiting at{" "}
					<code className="rounded bg-muted px-1 py-0.5 font-mono text-foreground">
						{request.redirectHost}
					</code>
					. Only approve if you just ran{" "}
					<code className="rounded bg-muted px-1 py-0.5 font-mono text-foreground">
						elara auth login
					</code>{" "}
					yourself.
				</p>
				{status.kind === "error" && (
					<p role="alert" className="font-medium text-destructive">
						{status.message}
					</p>
				)}
			</CardContent>
			<CardFooter className="flex justify-end gap-2">
				<Button variant="outline" onClick={onDeny} disabled={pending}>
					Deny
				</Button>
				<Button onClick={() => void onApprove()} disabled={pending}>
					{pending ? "Approving..." : "Approve"}
				</Button>
			</CardFooter>
		</Card>
	);
}
