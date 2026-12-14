// The page's messages to a server, sent one at a time and in order. See
// served.ts.

/** What became of one message: the server took it, could not be reached, or will take no more. */
export type Sent = "taken" | "retry" | "refused";

export class Outbox {
  private items: string[] = [];
  private open = false;
  private busy = false;

  /**
   * `post` sends one message. After "retry" the same message is sent again
   * once `wait` resolves. After "refused" the outbox drops what it holds and
   * sends nothing more.
   */
  constructor(
    private readonly post: (body: string) => Promise<Sent>,
    private readonly wait: () => Promise<void>,
    private readonly refused: () => void = () => {},
  ) {}

  /** Adds a message after the ones waiting. */
  push(body: string): void {
    this.items.push(body);
    void this.drain();
  }

  /** Starts or stops the sending. Messages pushed while it is stopped are kept. */
  setOpen(open: boolean): void {
    this.open = open;
    if (open) void this.drain();
  }

  private async drain(): Promise<void> {
    if (this.busy) return;
    this.busy = true;
    while (this.open && this.items.length > 0) {
      const sent = await this.post(this.items[0]);
      if (sent === "taken") {
        this.items.shift();
      } else if (sent === "refused") {
        this.items = [];
        this.open = false;
        this.refused();
      } else {
        await this.wait();
      }
    }
    this.busy = false;
  }
}
