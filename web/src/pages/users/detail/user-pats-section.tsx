import { Code, ConnectError } from "@connectrpc/connect";
import { useQuery } from "@connectrpc/connect-query";
import { ErrorCard } from "@/components/error-card";
import { PATTable } from "@/components/pat-table";
import { SkeletonList } from "@/components/skeleton-list";
import { listUserPATs } from "@/gen/elara/pat/v1/pat_service-PATService_connectquery";
import { usePATsEnabled } from "@/hooks/use-pats-enabled";

interface UserPATsSectionProps {
	readonly userId: string;
}

function isPermissionDenied(error: unknown): boolean {
	return ConnectError.from(error).code === Code.PermissionDenied;
}

/**
 * Admin view of another user's personal access tokens: list and revoke only —
 * a PAT is issued by its owner, never on someone's behalf. Hidden when PATs
 * are off or the caller may not see this user's tokens.
 */
export function UserPATsSection({ userId }: UserPATsSectionProps) {
	const patsEnabled = usePATsEnabled();
	const { data, isLoading, error } = useQuery(
		listUserPATs,
		{ userId },
		{ enabled: patsEnabled && !!userId, retry: false },
	);

	if (!patsEnabled) return null;
	if (error && isPermissionDenied(error)) return null;

	return (
		<section
			aria-labelledby="user-pats-heading"
			className="flex flex-col gap-3 rounded-xl border bg-card p-4"
		>
			<div className="flex flex-col gap-1">
				<h2 id="user-pats-heading" className="font-semibold text-base">
					Personal access tokens
				</h2>
				<p className="text-muted-foreground text-sm">
					Tokens this user generated for etcdctl and scripts. Each acts with the
					user's current rights; revoke one to cut it off immediately.
				</p>
			</div>
			{error && <ErrorCard message={error.message} />}
			{isLoading ? (
				<SkeletonList count={2} className="h-12" />
			) : (
				!error && (
					<PATTable
						pats={data?.pats ?? []}
						userId={userId}
						emptyDescription="This user has not generated any tokens."
					/>
				)
			)}
		</section>
	);
}
