/** The widest a menu grows before it truncates, in the CSS unit of the result. */
const MAX_CH = 40;
/** Room for the padding and the arrow around the text, in ch. */
const CHROME_CH = 6;

/** The CSS width that fits the longest of the labels, with room for the arrow; capped so one long name cannot take the bar. */
export function menuWidth(labels: readonly string[]): string {
	const longest = labels.reduce((max, label) => Math.max(max, label.length), 0);
	return `${Math.min(longest, MAX_CH) + CHROME_CH}ch`;
}
