import { useAuth } from "@/components/auth-provider";
import { PageShell } from "@/components/page-shell";
import { AuthType } from "@/gen/elara/auth/v1/auth_pb";
import { usePATsEnabled } from "@/hooks/use-pats-enabled";
import { PersonalAccessTokensSection } from "./components/personal-access-tokens-section";
import { SessionsSection } from "./components/sessions-section";

function Detail({ label, value }: Readonly<{ label: string; value: string }>) {
	return (
		<>
			<dt className="font-medium text-muted-foreground text-sm">{label}</dt>
			<dd className="text-sm">{value}</dd>
		</>
	);
}

export function ProfilePage() {
	const { state } = useAuth();
	const patsEnabled = usePATsEnabled();

	if (state.status !== "authenticated") return null;
	const { user } = state;
	// Passthrough mode (AuthType.NONE) has no sign-in, hence no sessions.
	const hasSessions = state.authType !== AuthType.NONE;

	return (
		<PageShell title="Profile">
			<section aria-label="Account" className="rounded-xl border bg-card p-4">
				<dl className="grid grid-cols-[8rem_1fr] gap-y-3">
					<Detail label="Name" value={user.name || "-"} />
					<Detail label="Email" value={user.email} />
				</dl>
			</section>
			{hasSessions && <SessionsSection />}
			{patsEnabled && <PersonalAccessTokensSection email={user.email} />}
		</PageShell>
	);
}
