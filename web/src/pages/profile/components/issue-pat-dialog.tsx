import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { useMutation } from "@connectrpc/connect-query";
import { zodResolver } from "@hookform/resolvers/zod";
import { useQueryClient } from "@tanstack/react-query";
import { addDays, endOfDay, format, isAfter, parseISO } from "date-fns";
import { Plus } from "lucide-react";
import { useCallback, useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { toast } from "sonner";
import { z } from "zod";
import { NamespaceMultiSelect } from "@/components/namespace-multi-select";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
	DialogTrigger,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { ScopeSchema } from "@/gen/elara/pat/v1/pat_pb";
import { issuePAT } from "@/gen/elara/pat/v1/pat_service-PATService_connectquery";
import { invalidate } from "@/lib/queries";
import { PATIssuedView } from "./pat-issued-view";

export const PAT_NAME_MAX_LENGTH = 128;

const EXPIRY_PRESETS = {
	"7d": { label: "7 days", days: 7 },
	"30d": { label: "30 days", days: 30 },
	"90d": { label: "90 days", days: 90 },
	"1y": { label: "1 year", days: 365 },
} as const satisfies Record<string, { label: string; days: number }>;

type ExpiryPreset = keyof typeof EXPIRY_PRESETS;
type ExpiryChoice = ExpiryPreset | "custom";

const EXPIRY_CHOICES = ["7d", "30d", "90d", "1y", "custom"] as const;

function isExpiryChoice(value: unknown): value is ExpiryChoice {
	return (
		typeof value === "string" &&
		(EXPIRY_CHOICES as readonly string[]).includes(value)
	);
}

/**
 * Resolves the chosen expiry to an instant: a preset counts days from now, a
 * custom date expires at the end of that local day. Returns null for an
 * unparsable custom date.
 */
export function resolveExpiry(
	choice: ExpiryChoice,
	customDate: string,
	now: Date = new Date(),
): Date | null {
	if (choice !== "custom") return addDays(now, EXPIRY_PRESETS[choice].days);
	if (!customDate) return null;
	const date = parseISO(customDate);
	if (Number.isNaN(date.getTime())) return null;
	return endOfDay(date);
}

const schema = z
	.object({
		name: z
			.string()
			.trim()
			.min(1, "Name is required")
			.max(
				PAT_NAME_MAX_LENGTH,
				`Name must be at most ${PAT_NAME_MAX_LENGTH} characters`,
			),
		expiry: z.enum(EXPIRY_CHOICES),
		customDate: z.string(),
		readOnly: z.boolean(),
		namespaces: z.array(z.string()),
	})
	.refine(
		(v) => {
			if (v.expiry !== "custom") return true;
			const at = resolveExpiry(v.expiry, v.customDate);
			return at !== null && isAfter(at, new Date());
		},
		{ path: ["customDate"], message: "Pick a date in the future" },
	);

type FormValues = z.infer<typeof schema>;

const defaultValues: FormValues = {
	name: "",
	expiry: "30d",
	customDate: "",
	readOnly: false,
	namespaces: [],
};

interface IssuedPAT {
	readonly name: string;
	readonly secret: string;
	readonly namespaces: readonly string[];
}

interface IssuePATDialogProps {
	/** The caller's email: the user name etcdctl logs in with. */
	readonly email: string;
}

export function IssuePATDialog({ email }: IssuePATDialogProps) {
	const [open, setOpen] = useState(false);
	const [issued, setIssued] = useState<IssuedPAT | null>(null);
	const [serverError, setServerError] = useState<string | null>(null);
	const queryClient = useQueryClient();

	const form = useForm<FormValues>({
		resolver: zodResolver(schema),
		defaultValues,
		mode: "onChange",
	});

	// Closing the dialog drops the form and the revealed secret, so the secret
	// is shown exactly once.
	const handleOpenChange = useCallback(
		(next: boolean) => {
			setOpen(next);
			if (!next) {
				form.reset(defaultValues);
				setIssued(null);
				setServerError(null);
			}
		},
		[form],
	);

	const mutation = useMutation(issuePAT, {
		onSuccess: (data, vars) => {
			const name = data.pat?.name || vars.name || "";
			toast.success(`Personal access token "${name}" generated`);
			invalidate(queryClient, "myPats");
			setIssued({
				name,
				secret: data.secret,
				namespaces: data.pat?.scope?.namespaces ?? vars.scope?.namespaces ?? [],
			});
		},
		// Validation failures (e.g. expiry beyond the allowed maximum) are shown
		// in the form so the user can correct them in place.
		onError: (err) => setServerError(ConnectError.from(err).rawMessage),
	});

	const onSubmit = (values: FormValues) => {
		const expiresAt = resolveExpiry(values.expiry, values.customDate);
		if (!expiresAt) return;
		setServerError(null);
		mutation.mutate({
			name: values.name.trim(),
			scope: create(ScopeSchema, {
				readOnly: values.readOnly,
				namespaces: values.namespaces,
			}),
			expiresAt: timestampFromDate(expiresAt),
		});
	};

	const expiry = useWatch({ control: form.control, name: "expiry" });
	const readOnly = useWatch({ control: form.control, name: "readOnly" });
	const namespaces = useWatch({ control: form.control, name: "namespaces" });
	const { errors } = form.formState;
	const [today] = useState(() => format(new Date(), "yyyy-MM-dd"));

	return (
		<Dialog open={open} onOpenChange={handleOpenChange}>
			<DialogTrigger render={<Button size="sm" />}>
				<Plus className="mr-1 h-4 w-4" />
				Generate token
			</DialogTrigger>
			<DialogContent>
				{issued ? (
					<PATIssuedView
						name={issued.name}
						secret={issued.secret}
						email={email}
						namespaces={issued.namespaces}
						onDone={() => handleOpenChange(false)}
					/>
				) : (
					<form onSubmit={form.handleSubmit(onSubmit)}>
						<DialogHeader>
							<DialogTitle>Generate personal access token</DialogTitle>
							<DialogDescription>
								Acts as you on the etcd port, with your current rights —
								optionally narrowed below. It can't be edited later.
							</DialogDescription>
						</DialogHeader>
						<div className="grid gap-4 py-4">
							<Field>
								<FieldLabel htmlFor="pat-name">Name</FieldLabel>
								<Input
									id="pat-name"
									placeholder="laptop etcdctl"
									aria-invalid={Boolean(errors.name)}
									{...form.register("name")}
								/>
								{errors.name && (
									<p role="alert" className="text-xs text-destructive">
										{errors.name.message}
									</p>
								)}
							</Field>

							<Field>
								<FieldLabel id="pat-expiry-label">Expires in</FieldLabel>
								<RadioGroup
									aria-labelledby="pat-expiry-label"
									value={expiry}
									onValueChange={(v) => {
										if (isExpiryChoice(v)) {
											form.setValue("expiry", v);
											// The custom-date rule depends on the choice, so
											// re-check both to clear a stale date error.
											void form.trigger(["expiry", "customDate"]);
										}
									}}
									className="flex flex-wrap gap-4"
								>
									{EXPIRY_CHOICES.map((choice) => (
										<div key={choice} className="flex items-center gap-2">
											<RadioGroupItem
												value={choice}
												id={`pat-expiry-${choice}`}
											/>
											<label
												htmlFor={`pat-expiry-${choice}`}
												className="cursor-pointer text-sm"
											>
												{choice === "custom"
													? "Custom date"
													: EXPIRY_PRESETS[choice].label}
											</label>
										</div>
									))}
								</RadioGroup>
								{expiry === "custom" && (
									<Input
										type="date"
										aria-label="Expiry date"
										min={today}
										aria-invalid={Boolean(errors.customDate)}
										{...form.register("customDate", {
											deps: ["expiry"],
										})}
									/>
								)}
								{errors.customDate && (
									<p role="alert" className="text-xs text-destructive">
										{errors.customDate.message}
									</p>
								)}
							</Field>

							<Field orientation="horizontal">
								<Checkbox
									id="pat-read-only"
									checked={readOnly}
									onCheckedChange={(checked) =>
										form.setValue("readOnly", checked, {
											shouldDirty: true,
										})
									}
								/>
								<FieldLabel htmlFor="pat-read-only" className="font-normal">
									Read-only
								</FieldLabel>
							</Field>

							<Field>
								<FieldLabel htmlFor="pat-namespaces">
									Namespaces (optional)
								</FieldLabel>
								<NamespaceMultiSelect
									id="pat-namespaces"
									value={namespaces}
									placeholder="All namespaces you can access"
									onChange={(next) =>
										form.setValue("namespaces", next, { shouldDirty: true })
									}
								/>
								<FieldDescription className="text-xs">
									Leave empty to cover every namespace you can access.
								</FieldDescription>
							</Field>

							{serverError && (
								<p
									role="alert"
									className="rounded-md border border-destructive/50 bg-destructive/10 p-3 text-destructive text-sm"
								>
									{serverError}
								</p>
							)}
						</div>
						<DialogFooter>
							<Button
								type="submit"
								disabled={!form.formState.isValid || mutation.isPending}
							>
								{mutation.isPending ? "Generating..." : "Generate"}
							</Button>
						</DialogFooter>
					</form>
				)}
			</DialogContent>
		</Dialog>
	);
}
