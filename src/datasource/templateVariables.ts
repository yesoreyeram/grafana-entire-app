import type { ScopedVars } from '@grafana/data';
import type { TemplateSrv } from '@grafana/runtime';

import { isVariableRef, type ParamValue } from './queryParams';

type Replace = TemplateSrv['replace'];

// An element that is exactly one variable reference, in any of Grafana's syntaxes:
// $name, ${name}, ${name.path}, ${name:format}, [[name]] and [[name:format]].
const SINGLE_REF = /^(?:\$\w+|\$\{\w+(?:\.[^:}]+)?(?::[^}]+)?\}|\[\[\w+(?::\w+)?\]\])$/;

/** Whether an array element is exactly one variable reference and nothing else. */
export function isSingleVariableRef(value: string): boolean {
  return SINGLE_REF.test(value);
}

/**
 * The values one array element stands for (UI-FR-15). A lone variable reference expands to one
 * element per variable value, collected with a formatter so a value that contains a comma stays
 * one element. Anything else (literal text, text around a reference, several references) is one
 * element: the interpolated string. An unknown variable is left as it is written.
 */
export function expandArrayElement(element: string, scopedVars: ScopedVars, replace: Replace): string[] {
  if (!isSingleVariableRef(element)) {
    return [replace(element, scopedVars, 'csv')];
  }
  const collected: string[] = [];
  let formatted = false;
  const text = replace(element, scopedVars, (value: string | string[]) => {
    formatted = true;
    collected.push(...[value].flat().map(String));
    return '';
  });
  // An explicit format in the reference (${v:pipe}) wins over the formatter, and an unknown
  // variable never reaches it: both leave the interpolated text as the single value.
  return formatted ? collected : [text];
}

/** Resolves dashboard variables in a query's params, keeping string params as strings. */
export function resolveParams(
  params: Record<string, ParamValue>,
  scopedVars: ScopedVars,
  replace: Replace
): Record<string, ParamValue> {
  const resolved: Record<string, ParamValue> = {};
  for (const [key, value] of Object.entries(params)) {
    resolved[key] = Array.isArray(value)
      ? value.flatMap((element) => expandArrayElement(element, scopedVars, replace))
      : replace(value, scopedVars, 'csv');
  }
  return resolved;
}

/**
 * The keys of the params whose stored value refers to a dashboard variable (MAN-FR-19). The backend
 * skips their options check, since a variable can hold any value; numbers are still checked.
 */
export function variableParamKeys(params: Record<string, ParamValue>): string[] {
  return Object.entries(params)
    .filter(([, value]) => [value].flat().some(isVariableRef))
    .map(([key]) => key);
}
