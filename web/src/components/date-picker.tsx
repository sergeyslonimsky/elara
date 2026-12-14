import { format, isValid, parse, startOfDay } from "date-fns";
import { CalendarIcon, XIcon } from "lucide-react";
import { useState } from "react";
import type { Matcher } from "react-day-picker";
import { Button } from "@/components/ui/button";
import { Calendar } from "@/components/ui/calendar";
import {
	Popover,
	PopoverContent,
	PopoverTrigger,
} from "@/components/ui/popover";
import { cn } from "@/lib/utils";

/** The string format a DatePicker value uses: a local calendar day. */
export const DAY_FORMAT = "yyyy-MM-dd";

/** Parses a `yyyy-MM-dd` local calendar day; empty or invalid gives undefined. */
export function parseDay(day: string | undefined): Date | undefined {
	if (!day) return undefined;
	const date = parse(day, DAY_FORMAT, new Date());
	return isValid(date) ? date : undefined;
}

/** Formats a date as its `yyyy-MM-dd` local calendar day. */
export function formatDay(date: Date): string {
	return format(date, DAY_FORMAT);
}

interface DatePickerProps {
	/** The picked day as `yyyy-MM-dd` (local); "" when empty. */
	readonly value: string;
	readonly onChange: (value: string) => void;
	/** Earliest selectable day, `yyyy-MM-dd`, inclusive. */
	readonly min?: string;
	/** Latest selectable day, `yyyy-MM-dd`, inclusive. */
	readonly max?: string;
	readonly placeholder?: string;
	/** Shows a control that resets the value to "". */
	readonly clearable?: boolean;
	/** Accessible name of the clear control. */
	readonly clearLabel?: string;
	readonly disabled?: boolean;
	readonly id?: string;
	readonly className?: string;
	readonly "aria-label"?: string;
	readonly "aria-invalid"?: boolean;
}

/**
 * A single-day picker: a button showing the picked day that opens a calendar
 * in a popover. The value is a local calendar day, never shifted through UTC.
 */
export function DatePicker({
	value,
	onChange,
	min,
	max,
	placeholder = "Pick a date",
	clearable = false,
	clearLabel = "Clear date",
	disabled = false,
	id,
	className,
	"aria-label": ariaLabel,
	"aria-invalid": ariaInvalid,
}: DatePickerProps) {
	const [open, setOpen] = useState(false);
	const selected = parseDay(value);
	const minDate = parseDay(min);
	const maxDate = parseDay(max);

	const disabledDays: Matcher[] = [];
	if (minDate) disabledDays.push({ before: minDate });
	if (maxDate) disabledDays.push({ after: maxDate });

	// With nothing picked, open on the month nearest to today that has
	// selectable days.
	const [today] = useState(() => startOfDay(new Date()));
	let defaultMonth = selected;
	if (!defaultMonth && minDate && today < minDate) defaultMonth = minDate;
	if (!defaultMonth && maxDate && today > maxDate) defaultMonth = maxDate;

	const handleSelect = (date: Date | undefined) => {
		if (date) {
			onChange(formatDay(date));
		} else if (clearable) {
			// Clicking the picked day again deselects it.
			onChange("");
		}
		setOpen(false);
	};

	const showClear = clearable && value !== "" && !disabled;

	return (
		<div className={cn("relative", className)}>
			<Popover open={open} onOpenChange={setOpen}>
				<PopoverTrigger
					render={
						<Button
							id={id}
							type="button"
							variant="outline"
							disabled={disabled}
							aria-label={ariaLabel}
							aria-invalid={ariaInvalid || undefined}
							className={cn(
								"w-full justify-start font-normal",
								!selected && "text-muted-foreground",
								showClear && "pr-8",
							)}
						/>
					}
				>
					<CalendarIcon aria-hidden="true" />
					<span className="truncate">
						{selected ? format(selected, "PP") : placeholder}
					</span>
				</PopoverTrigger>
				<PopoverContent className="w-auto p-0" align="start">
					<Calendar
						mode="single"
						selected={selected}
						onSelect={handleSelect}
						defaultMonth={defaultMonth}
						disabled={disabledDays}
					/>
				</PopoverContent>
			</Popover>
			{showClear && (
				<Button
					type="button"
					variant="ghost"
					size="icon-xs"
					aria-label={clearLabel}
					className="absolute top-1/2 right-1 -translate-y-1/2 text-muted-foreground"
					onClick={() => onChange("")}
				>
					<XIcon aria-hidden="true" />
				</Button>
			)}
		</div>
	);
}
