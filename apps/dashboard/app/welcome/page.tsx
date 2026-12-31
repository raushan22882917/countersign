import type { Metadata } from "next";
import { Welcome } from "./welcome";

export const metadata: Metadata = { title: "Worlo: what can’t be undone takes two signatures", description: "People and AI agents ask before they delete, grant or switch off something important. Someone else approves the exact operation with a passkey, and it runs once." };
export default function Page() { return <Welcome />; }
