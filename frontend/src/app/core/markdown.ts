import DOMPurify from 'dompurify';
import { marked } from 'marked';

/** Renders user-authored Markdown to sanitized HTML. */
export function renderMarkdown(src: string): string {
  return DOMPurify.sanitize(marked.parse(src ?? '', { async: false, gfm: true, breaks: true }) as string);
}
