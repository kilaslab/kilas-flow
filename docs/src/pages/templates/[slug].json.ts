// /templates/<slug>.json: the workflow itself, for a script, a coding agent or
// `kilasflow workflow create --file`.
import { asJSON, workflows } from '../../lib/templates.mjs';

export const getStaticPaths = () => Object.keys(workflows).map((slug) => ({ params: { slug } }));

export const GET = ({ params }: { params: { slug: string } }) => new Response(asJSON(params.slug), { headers: { 'Content-Type': 'application/json' } });
