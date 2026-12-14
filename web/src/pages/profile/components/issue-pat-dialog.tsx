import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import { useMutation } from "@connectrpc/connect-query";
import { zodResolver } from "@hookform/resolvers/zod";
import { useQueryClient } from "@tanstack/react-query";
import { format } from "date-fns";
import { Plus } from "lucide-react";
import { useCallback, useMemo, useRef, useState } from "react";
import { Controller, useForm, useWatch } from "react-hook-form";
import { toast } from "sonner";
import { z } from "zod";
import { DatePicker } from "@/components/date-picker";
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
import type { IssuePATResponse } from "@/gen/elara/pat/v1/pat_service_pb";
import { invalidate } from "@/lib/queries";
import {
	EXPIRY_CHOICES,
	type ExpiryLimits,
	expiryOptions,
	isExpiryChoice,
	lastAllowedDate,
	resolveExpiry,
} from "./pat-expiry";
import { PATIssuedView } from "./pat-issued-view";

export const PAT_NAME_MAX_LENGTH = 128;

function buildSchema(limits: ExpiryLimits) {
	return z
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
		.superRefine((v, ctx) => {
			if (v.expiry !== "custom") return;
			const resolved = resolveExpiry(
				v.expiry,
				v.customDate,
				limits,
				Date.now(),
			);
			if (resolved.kind === "invalid") {
				ctx.addIssue({
					code: "custom",
					path: ["customDate"],
					message: resolved.reason,
				});
			}
		});
}

type FormValues = z.infer<ReturnType<typeof buildSchema>>;

const defaultValues: FormValues = {
	name: "",
	expiry: "default",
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
	/** Server expiry limits from the capabilities. */
	readonly limits?: ExpiryLimits;
}

const NO_LIMITS: ExpiryLimits = {};

export function IssuePATDialog({
	email,
	limits = NO_LIMITS,
}: IssuePATDialogProps) {
	const [open, setOpen] = useState(false);
	const [issued, setIssued] = useState<IssuedPAT | null>(null);
	const [serverError, setServerError] = useState<string | null>(null);
	// Bumped on every close: a request answered after its dialog session ended
	// must not reveal its secret (or error) in a later session.
	const sessionRef = useRef(0);
	const queryClient = useQueryClient();

	const schema = useMemo(() => buildSchema(limits), [limits]);
	const options = useMemo(() => expiryOptions(limits), [limits]);

	const form = useForm<FormValues>({
		resolver: zodResolver(schema),
		defaultValues,
		mode: "onChange",
	});

	const mutation = useMutation(issuePAT, {
		onSuccess: (data, vars) => {
			const name = data.pat?.name || vars.name || "";
			toast.success(`Personal access token "${name}" generated`);
			invalidate(queryClient, "myPats");
		},
	});
	const { reset: resetMutation } = mutation;

	// Closing the dialog drops the form, the mutation state and the revealed
	// secret, so the secret is shown exactly once.
	const handleOpenChange = useCallback(
		(next: boolean) => {
			setOpen(next);
			if (!next) {
				sessionRef.current += 1;
				form.reset(defaultValues);
				resetMutation();
				setIssued(null);
				setServerError(null);
			}
		},
		[form, resetMutation],
	);

	const onSubmit = (values: FormValues) => {
		const resolved = resolveExpiry(
			values.expiry,
			values.customDate,
			limits,
			Date.now(),
		);
		if (resolved.kind === "invalid") return;
		setServerError(null);
		const session = sessionRef.current;
		const namespaces = values.namespaces;
		mutation.mutate(
			{
				name: values.name.trim(),
				scope: create(ScopeSchema, {
					readOnly: values.readOnly,
					namespaces,
				}),
				expiresAt:
					resolved.kind === "at" ? timestampFromDate(resolved.at) : undefined,
			},
			{
				onSuccess: (data: IssuePATResponse) => {
					if (session !== sessionRef.current) return;
					setIssued({
						name: data.pat?.name || values.name.trim(),
						secret: data.secret,
						namespaces: data.pat?.scope?.namespaces ?? namespaces,
					});
				},
				// Validation failures (e.g. expiry beyond the allowed maximum) are
				// shown in the form so the user can correct them in place.
				onError: (err: Error) => {
					if (session !== sessionRef.current) return;
					setServerError(ConnectError.from(err).rawMessage);
				},
			},
		);
	};

	const expiry = useWatch({ control: form.control, name: "expiry" });
	const readOnly = useWatch({ control: form.control, name: "readOnly" });
	const namespaces = useWatch({ control: form.control, name: "namespaces" });
	const { errors } = form.formState;
	const [dateBounds] = useState(() => {
		const now = Date.now();
		return {
			min: format(now, "yyyy-MM-dd"),
			max: lastAllowedDate(limits, now),
		};
	});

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
					<form
						// handleSubmit is invoked per submit event, not during render:
						// onSubmit reads the clock and the session ref.
						onSubmit={(e) => void form.handleSubmit(onSubmit)(e)}
					>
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
									{options.map((option) => (
										<div key={option.value} className="flex items-center gap-2">
											<RadioGroupItem
												value={option.value}
												id={`pat-expiry-${option.value}`}
											/>
											<label
												htmlFor={`pat-expiry-${option.value}`}
												className="cursor-pointer text-sm"
											>
												{option.label}
											</label>
										</div>
									))}
								</RadioGroup>
								{expiry === "custom" && (
									<Controller
										control={form.control}
										name="customDate"
										rules={{ deps: ["expiry"] }}
										render={({ field }) => (
											<DatePicker
												aria-label="Expiry date"
												value={field.value}
												onChange={field.onChange}
												min={dateBounds.min}
												max={dateBounds.max}
												aria-invalid={Boolean(errors.customDate)}
											/>
										)}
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
