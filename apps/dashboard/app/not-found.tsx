import Link from "next/link";
import { Doc } from "./welcome/frame";

export default function NotFound() { return <Doc title="This page does not exist" lead="The address may be incomplete, or the page has moved."><p><Link className="see" href="/">Go to Worlo</Link></p></Doc>; }
