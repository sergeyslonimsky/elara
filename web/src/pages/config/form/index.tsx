import { subject } from "@casl/ability";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowLeft } from "lucide-react";
import { useState } from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router";
import { toast } from "sonner";
import { useAbility } from "@/auth/ability-context";
import { PageShell } from "@/components/page-shell";
import { PathBreadcrumb } from "@/components/path-breadcrumb";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import {
	createConfig,
	getConfig,
	updateConfig,
} from "@/gen/elara/config/v1/config_service-ConfigService_connectquery";
import { parentPathOf } from "@/hooks/use-back-link";
import { formatToString, stringToProtoFormat } from "@/lib/format";
import { invalidateAllConfigData } from "@/lib/queries";
import { toastError } from "@/lib/toast";
import { ContentCard } from "./content-card";
import { MetadataEditor } from "./metadata-editor";

function submitButtonLabel(isEdit: boolean, isPending: boolean): string {
	if (isPending) return isEdit ? "Saving..." : "Creating...";
	return isEdit ? "Save Changes" : "Create Config";
}

export function ConfigFormPage() {
	const { namespace: namespaceParam, "*": splat = "" } = useParams();
	const namespace = namespaceParam ?? "";
	const currentPath = splat ? `/${splat}` : "/";
	const navigate = useNavigate();
	const queryClient = useQueryClient();

	const location = useLocation();

	const isEdit = location.pathname.startsWith("/config/edit/");

	const configPath = isEdit ? currentPath : "";
	const parentPath = isEdit ? parentPathOf(currentPath) : currentPath;

	const [filename, setFilename] = useState("");
	const [content, setContent] = useState("");
	const [format, setFormat] = useState("auto");
	const [metadata, setMetadata] = useState<Record<string, string>>({});
	const [version, setVersion] = useState<bigint>(0n);

	const { data: existing } = useQuery(
		getConfig,
		isEdit ? { path: configPath, namespace } : undefined,
	);

	// Seed the editable fields from the fetched config once per route
	// (edit/new, namespace, path). Done with the "adjust state during render"
	// pattern rather than an effect: `loadedKey` records which route the
	// fields were last seeded for, so a refetch after save never clobbers
	// in-progress edits, while navigating to another config re-seeds them.
	const routeKey = `${isEdit ? "edit" : "new"}:${namespace}:${configPath}`;
	const [loadedKey, setLoadedKey] = useState<string | null>(null);
	if (isEdit && existing?.config && loadedKey !== routeKey) {
		const cfg = existing.config;
		setLoadedKey(routeKey);
		setFilename(cfg.path.split("/").pop() ?? "");
		setContent(cfg.content);
		setFormat(formatToString(cfg.format));
		setVersion(cfg.version);
		setMetadata(
			cfg.metadata ? Object.fromEntries(Object.entries(cfg.metadata)) : {},
		);
	} else if (!isEdit && loadedKey !== null) {
		// Leaving edit mode forgets the seeded route, so returning to it re-seeds.
		setLoadedKey(null);
	}

	const newFullPath =
		parentPath === "/" ? `/${filename}` : `${parentPath}/${filename}`;
	const fullPath = isEdit ? configPath : newFullPath;

	const protoFormat = stringToProtoFormat(format);

	const createMutation = useMutation(createConfig, {
		onSuccess: () => {
			toast.success(`Config "${fullPath}" created`);
			invalidateAndNavigate();
		},
		onError: toastError,
	});

	const updateMutation = useMutation(updateConfig, {
		onSuccess: () => {
			toast.success("Config updated");
			invalidateAndNavigate();
		},
		onError: toastError,
	});

	function invalidateAndNavigate() {
		invalidateAllConfigData(queryClient);
		void navigate(
			isEdit
				? `/config/${namespace}${configPath}`
				: `/browse/${namespace}${parentPath}`,
		);
	}

	const handleSubmit = (e: React.FormEvent) => {
		e.preventDefault();
		if (isEdit) {
			updateMutation.mutate({
				path: fullPath,
				namespace,
				content,
				format: protoFormat,
				version,
				metadata,
			});
		} else {
			createMutation.mutate({
				path: fullPath,
				content,
				namespace,
				format: protoFormat,
				metadata,
			});
		}
	};

	const ability = useAbility();
	const canWriteConfig = ability.can(
		"write",
		subject("Namespace", { domain: namespace }),
	);

	const isPending = createMutation.isPending || updateMutation.isPending;
	const backTo = isEdit
		? `/config/${namespace}${configPath}`
		: `/browse/${namespace}${parentPath}`;

	return (
		<PageShell title={isEdit ? "Edit Config" : "New Config"}>
			<div className="flex min-h-7 items-center">
				<PathBreadcrumb
					namespace={namespace}
					path={isEdit ? configPath : parentPath}
				/>
			</div>
			<div>
				<Button variant="ghost" size="sm" render={<Link to={backTo} />}>
					<ArrowLeft className="mr-1 h-4 w-4" />
					Back
				</Button>
			</div>

			<form onSubmit={handleSubmit} className="grid gap-4 lg:grid-cols-3">
				<div className="space-y-4 lg:col-span-2">
					<ContentCard
						isEdit={isEdit}
						namespace={namespace}
						configPath={configPath}
						parentPath={parentPath}
						fullPath={fullPath}
						filename={filename}
						onFilenameChange={setFilename}
						format={format}
						onFormatChange={setFormat}
						content={content}
						onContentChange={setContent}
						protoFormat={protoFormat}
						readOnly={!canWriteConfig}
					/>
				</div>

				<div className="space-y-4">
					<MetadataEditor
						metadata={metadata}
						onChange={setMetadata}
						readOnly={!canWriteConfig}
					/>

					<Separator />

					{canWriteConfig && (
						<Button
							type="submit"
							className="w-full"
							disabled={isPending || !filename || !content}
						>
							{submitButtonLabel(isEdit, isPending)}
						</Button>
					)}
				</div>
			</form>
		</PageShell>
	);
}
