const label = /^[\p{L}\p{N}](?:[\p{L}\p{N}-]{0,61}[\p{L}\p{N}])?$/u

/** Whether name can be a domain: at least two labels of letters, digits and inner hyphens. */
export const validDomain = (name: string) => name.length <= 253 && name.split('.').length > 1 && name.split('.').every((l) => label.test(l))

/** What is left of a pasted address: "https://Example.com/page" → "example.com". */
export const bareDomain = (text: string) =>
  text
    .trim()
    .toLowerCase()
    .replace(/^[a-z]+:\/\//, '')
    .replace(/[/?#:].*$/, '')
    .replace(/\.$/, '')
