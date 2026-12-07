import { useAuth } from "@/components/auth-provider";
import { PageShell } from "@/components/page-shell";
import { usePATsEnabled } from "@/hooks/use-pats-enabled";
import { PersonalAccessTokensSection } from "./components/personal-access-tokens-section";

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

	return (
		<PageShell title="Profile">
			<section aria-label="Account" className="rounded-xl border bg-card p-4">
				<dl className="grid grid-cols-[8rem_1fr] gap-y-3">
					<Detail label="Name" value={user.name || "-"} />
					<Detail label="Email" value={user.email} />
				</dl>
			</section>
			{patsEnabled && <PersonalAccessTokensSection email={user.email} />}
		</PageShell>
	);
}
