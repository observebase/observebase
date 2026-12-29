import { withOccurrenceKeys } from "@/lib/occurrence-keys"
import { safeUrl } from "@/panels/text/safe-url"

import type { Service } from "./queries"

export function ServiceLinks({ links }: { links: Service["links"] }) {
  if (links.length === 0) {
    return <span className="text-muted-foreground">No links</span>
  }
  return (
    <ul className="flex min-w-0 flex-wrap gap-x-3 gap-y-1">
      {withOccurrenceKeys(links, (link) => link.url).map(
        ({ key, item: link }) => (
          <li key={key} className="min-w-0">
            <a
              href={safeUrl(link.url)}
              target="_blank"
              rel="noreferrer noopener"
              title={link.url}
              className="block truncate underline underline-offset-4"
            >
              {link.title}
            </a>
          </li>
        )
      )}
    </ul>
  )
}
