import { defineCollection } from 'astro:content';
import { z } from 'astro/zod';
import { docsLoader } from '@astrojs/starlight/loaders';
import { docsSchema } from '@astrojs/starlight/schema';
import { templateCategories } from './lib/template-categories.mjs';

// Only the `docs` collection. Starlight also looks for an `i18n` collection and
// warns on every build that it is missing; declaring an empty one does not
// silence that and adds a second warning about the absent directory, so the site
// stays single-collection until it is actually translated.
export const collections = {
	docs: defineCollection({
		loader: docsLoader(),
		schema: docsSchema({
			// A page under templates/ says where it stands in the gallery and which
			// services it needs an account at.
			extend: z.object({
				workflowTemplate: z.object({ category: z.enum(templateCategories), uses: z.array(z.string()) }).optional(),
			}),
		}),
	}),
};
