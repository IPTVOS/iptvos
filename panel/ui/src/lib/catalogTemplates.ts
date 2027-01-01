import type { CatalogContent, TemplateCategory } from './types';

/** A category of a template by its type and name, as the panel compares them. */
export const categoryKey = (type: string, name: string) => `${type}:${name.trim().toLowerCase()}`;

/** The template with a prefix in front of every name ("DE | "). */
export function withPrefix(content: CatalogContent, prefix: string): CatalogContent {
  if (!prefix.trim()) return content;
  return {
    categories: content.categories.map((c) => ({ ...c, name: prefix + c.name })),
    bouquets: content.bouquets.map((b) => ({ ...b, name: prefix + b.name })),
  };
}

/**
 * What is sent: the ticked categories and bouquets. A bouquet keeps its
 * ticked categories and those the panel already has; the others fall away,
 * and the positions it names them by move with them.
 */
export function pickContent(content: CatalogContent, skip: Set<string>, hasCategory: Set<string>, hasBouquet: Set<string>): CatalogContent {
  const categories: TemplateCategory[] = [];
  const moved = new Map<number, number>();
  content.categories.forEach((c, i) => {
    if (!hasCategory.has(categoryKey(c.type, c.name)) && skip.has(`c${i}`)) return;
    moved.set(i, categories.length);
    categories.push(c);
  });
  const bouquets = content.bouquets
    .filter((b, i) => !skip.has(`b${i}`) && !hasBouquet.has(b.name.trim().toLowerCase()))
    .map((b) => ({ ...b, categories: (b.categories ?? []).flatMap((p) => moved.get(p) ?? []) }));
  return { categories, bouquets };
}
