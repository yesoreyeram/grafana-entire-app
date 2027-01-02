import type { ErrorObject } from 'ajv';

/** Checks a decoded manifest against the JSON Schema; the violations are in `errors` afterwards. */
export declare const validate: { (value: unknown): boolean; errors?: ErrorObject[] | null };
export default validate;
