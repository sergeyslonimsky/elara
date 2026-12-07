import { Check, Copy } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { cn } from "@/lib/utils";

interface CopyButtonProps {
	readonly value: string;
	readonly label: string;
	readonly className?: string;
}

export function CopyButton({ value, label, className }: CopyButtonProps) {
	const [copied, setCopied] = useState(false);
	const timer = useRef<ReturnType<typeof setTimeout> | null>(null);

	useEffect(
		() => () => {
			if (timer.current) clearTimeout(timer.current);
		},
		[],
	);

	const handleCopy = useCallback(async () => {
		try {
			await navigator.clipboard.writeText(value);
			setCopied(true);
			if (timer.current) clearTimeout(timer.current);
			timer.current = setTimeout(() => setCopied(false), 2000);
		} catch {
			toast.error(`Failed to copy ${label.toLowerCase()}`);
		}
	}, [value, label]);

	return (
		<Button
			type="button"
			variant="outline"
			size="icon"
			onClick={handleCopy}
			aria-label={`Copy ${label.toLowerCase()}`}
			className={cn("shrink-0", className)}
		>
			{copied ? (
				<Check className="h-4 w-4 text-emerald-500" />
			) : (
				<Copy className="h-4 w-4" />
			)}
		</Button>
	);
}

interface CopyFieldProps {
	readonly id: string;
	readonly label: string;
	readonly value: string;
	readonly multiline?: boolean;
	readonly className?: string;
}

/** A labelled read-only value with a copy-to-clipboard button. */
export function CopyField({
	id,
	label,
	value,
	multiline = false,
	className,
}: CopyFieldProps) {
	return (
		<Field className={className}>
			<FieldLabel htmlFor={id}>{label}</FieldLabel>
			<div className="flex items-start gap-2">
				{multiline ? (
					<Textarea
						id={id}
						readOnly
						value={value}
						rows={3}
						className="resize-none break-all font-mono text-xs"
						onFocus={(e) => e.currentTarget.select()}
					/>
				) : (
					<Input
						id={id}
						readOnly
						value={value}
						className="font-mono text-xs"
						onFocus={(e) => e.currentTarget.select()}
					/>
				)}
				<CopyButton value={value} label={label} />
			</div>
		</Field>
	);
}
