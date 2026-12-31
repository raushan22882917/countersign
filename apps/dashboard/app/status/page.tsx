import type { Metadata } from "next";
import { Doc } from "../welcome/frame";
import { Live } from "./live";

export const metadata: Metadata = { title: "Worlo status", description: "Whether each part of Worlo is working right now." };
export default function Page() { return <Doc title="Is Worlo working" lead="Read live from the server. If a part is down, requests wait or expire. Nothing runs without its approvals."><Live /></Doc>; }
