import { TriangleAlert } from "lucide-react";
import { CopyField } from "@/components/copy-field";
import { Button } from "@/components/ui/button";
import {
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";

const ETCD_ENDPOINT_PLACEHOLDER = "<host>:2379";

export function buildEtcdctlExample(username: string, rawToken: string) {
	return `etcdctl --endpoints=${ETCD_ENDPOINT_PLACEHOLDER} --user ${username}:${rawToken} get <key>`;
}

interface TokenCreatedViewProps {
	readonly username: string;
	readonly rawToken: string;
	readonly onDone: () => void;
}

export function TokenCreatedView({
	username,
	rawToken,
	onDone,
}: TokenCreatedViewProps) {
	return (
		<>
			<DialogHeader>
				<DialogTitle>Token created</DialogTitle>
				<DialogDescription>
					Use the username and token below as etcd credentials.
				</DialogDescription>
			</DialogHeader>
			<div className="flex flex-col gap-4 py-2">
				<div
					role="alert"
					className="flex gap-2 rounded-md border border-amber-500/50 bg-amber-500/10 p-3 text-sm"
				>
					<TriangleAlert className="mt-0.5 h-4 w-4 shrink-0 text-amber-500" />
					<p>
						Copy the token now — it is shown only once and cannot be retrieved
						later. Store it in a secret manager.
					</p>
				</div>
				<CopyField id="tc-username" label="Username" value={username} />
				<CopyField id="tc-token" label="Token" value={rawToken} />
				<CopyField
					id="tc-example"
					label="Example"
					value={buildEtcdctlExample(username, rawToken)}
					multiline
				/>
			</div>
			<DialogFooter>
				<Button onClick={onDone}>Done</Button>
			</DialogFooter>
		</>
	);
}
