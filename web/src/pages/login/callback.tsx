import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { useEffect, useRef } from "react";
import { useNavigate, useSearchParams } from "react-router";
import { ErrorCard } from "@/components/error-card";
import { oIDCCallback } from "@/gen/elara/auth/v1/auth_service-AuthService_connectquery";
import { me } from "@/gen/elara/profile/v1/profile_service-ProfileService_connectquery";
import { consumeReturnTo } from "@/lib/return-to";

export function CallbackPage() {
	const [searchParams] = useSearchParams();
	const queryClient = useQueryClient();
	const navigate = useNavigate();
	const mutation = useMutation(oIDCCallback);
	const { mutate } = mutation;
	const called = useRef(false);

	const code = searchParams.get("code");
	const state = searchParams.get("state");

	useEffect(() => {
		if (!code || !state || called.current) {
			return;
		}
		called.current = true;

		// Strip code+state from URL so any remount (HMR, browser back-forward
		// cache, React Router state churn) sees an empty querystring and
		// cannot re-fire mutate with the same one-time-use OAuth code.
		window.history.replaceState({}, "", window.location.pathname);

		mutate(
			{ code, state },
			{
				onSuccess: async () => {
					await queryClient.invalidateQueries({
						queryKey: createConnectQueryKey({
							schema: me,
							cardinality: "finite",
						}),
					});
					void navigate(consumeReturnTo(), { replace: true });
				},
			},
		);
	}, [code, state, queryClient, mutate, navigate]);

	if (!code || !state) {
		return (
			<div className="flex min-h-screen items-center justify-center bg-muted/40 p-4">
				<ErrorCard message="Invalid Callback: Missing code or state from identity provider." />
			</div>
		);
	}

	if (mutation.isError) {
		return (
			<div className="flex min-h-screen items-center justify-center bg-muted/40 p-4">
				<ErrorCard
					message={mutation.error.message || "An unexpected error occurred"}
				/>
			</div>
		);
	}

	return (
		<div className="flex min-h-screen items-center justify-center bg-muted/40 p-4">
			<div className="flex flex-col items-center gap-4 text-center">
				<Loader2 className="h-8 w-8 animate-spin text-primary" />
				<div className="space-y-1">
					<h2 className="text-xl font-semibold">Authenticating</h2>
					<p className="text-sm text-muted-foreground">
						Please wait while we complete your sign-in.
					</p>
				</div>
			</div>
		</div>
	);
}
