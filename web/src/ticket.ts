import { encode, newSecret, type Room } from './encoding.ts';

const name = (id: string) => `ticket-${id}`;

/** The ticket of a download that this tab began, also before the page was opened again. */
export function ticketFor(id: string): string | undefined {
  try {
    return sessionStorage.getItem(name(id)) ?? undefined;
  } catch {
    return undefined;
  }
}

/** Gives the ticket for a download, and remembers it before the server counts it. */
export function takeTicket(id: string): string {
  const ticket = ticketFor(id) ?? encode(newSecret());
  try {
    sessionStorage.setItem(name(id), ticket);
  } catch {
    // Without a storage a page that is opened again counts as another download.
  }
  return ticket;
}

/** What a receiver shows the server. With a ticket he is not held up by others who try passwords. */
export function proofOf({ link, access }: Room, ticket?: string): string {
  return [link, access, ticket].filter((part) => part !== undefined).join('.');
}
