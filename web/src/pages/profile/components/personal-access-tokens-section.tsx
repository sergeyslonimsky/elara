import { useQuery } from "@connectrpc/connect-query";
import { useMemo } from "react";
import { ErrorCard } from "@/components/error-card";
import { PATTable } from "@/components/pat-table";
import { SkeletonList } from "@/components/skeleton-list";
import { listMyPATs } from "@/gen/elara/pat/v1/pat_service-PATService_connectquery";
import { usePATSettings } from "@/hooks/use-pats-enabled";
import { IssuePATDialog } from "./issue-pat-dialog";

interface PersonalAccessTokensSectionProps {
	readonly email: string;
}

/** The caller's own personal access tokens: list, generate and revoke. */
export function PersonalAccessTokensSection({
	email,
}: PersonalAccessTokensSectionProps) {
	const { data, isLoading, error } = useQuery(listMyPATs, {});
	const { defaultTtlMs, maxTtlMs } = usePATSettings();
	const limits = useMemo(
		() => ({ defaultTtlMs, maxTtlMs }),
		[defaultTtlMs, maxTtlMs],
	);

	return (
		<section
			aria-labelledby="pats-heading"
			className="flex flex-col gap-3 rounded-xl border bg-card p-4"
		>
			<div className="flex items-start justify-between gap-4">
				<div className="flex flex-col gap-1">
					<h2 id="pats-heading" className="font-semibold text-base">
						Personal access tokens
					</h2>
					<p className="max-w-2xl text-muted-foreground text-sm">
						Use etcdctl or scripts on the etcd port as yourself:{" "}
						<code className="font-mono text-xs">
							etcdctl --user={email} --password=&lt;token&gt;
						</code>
						. A token has no rights of its own — it gets your current rights
						from your groups, optionally narrowed to read-only or some
						namespaces. Not to be confused with service tokens, which are for
						3rd-party services. To change a token, revoke it and generate a new
						one.
					</p>
				</div>
				<IssuePATDialog email={email} limits={limits} />
			</div>

			{error && <ErrorCard message={error.message} />}
			{isLoading ? (
				<SkeletonList count={3} className="h-12" />
			) : (
				!error && (
					<PATTable
						pats={data?.pats ?? []}
						emptyDescription="Generate a token to use etcdctl or scripts as yourself."
					/>
				)
			)}
		</section>
	);
}
