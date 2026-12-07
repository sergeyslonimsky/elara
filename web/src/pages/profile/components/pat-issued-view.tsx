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

/**
 * etcdctl logs in as the PAT's owner: the user name is the owner's email and
 * the password is the PAT secret. The key prefix points at the first scoped
 * namespace, or a placeholder when the PAT covers every namespace.
 */
export function buildPATEtcdctlExample(
	email: string,
	secret: string,
	namespaces: readonly string[],
): string {
	const ns = namespaces[0] ?? "<namespace>";
	return `etcdctl --endpoints=${ETCD_ENDPOINT_PLACEHOLDER} --user=${email} --password=${secret} get /${ns}/ --prefix`;
}

interface PATIssuedViewProps {
	readonly name: string;
	readonly secret: string;
	readonly email: string;
	readonly namespaces: readonly string[];
	readonly onDone: () => void;
}

export function PATIssuedView({
	name,
	secret,
	email,
	namespaces,
	onDone,
}: PATIssuedViewProps) {
	return (
		<>
			<DialogHeader>
				<DialogTitle>Token generated</DialogTitle>
				<DialogDescription>
					<span className="font-medium">{name}</span> is ready. Log in with your
					email as the etcd user name and the token below as the password.
				</DialogDescription>
			</DialogHeader>
			<div className="flex flex-col gap-4 py-2">
				<div
					role="alert"
					className="flex gap-2 rounded-md border border-amber-500/50 bg-amber-500/10 p-3 text-sm"
				>
					<TriangleAlert className="mt-0.5 h-4 w-4 shrink-0 text-amber-500" />
					<p>
						Copy the token now — you won't see it again. If you lose it, revoke
						it and generate a new one.
					</p>
				</div>
				<CopyField id="pat-secret" label="Token" value={secret} />
				<CopyField
					id="pat-example"
					label="Example"
					value={buildPATEtcdctlExample(email, secret, namespaces)}
					multiline
				/>
			</div>
			<DialogFooter>
				<Button onClick={onDone}>Done</Button>
			</DialogFooter>
		</>
	);
}
