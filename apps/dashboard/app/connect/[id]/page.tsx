import { ids } from "../items";
import { Guide } from "../guide";

export const dynamicParams = false;
export const generateStaticParams = () => ids.map((id) => ({ id }));
export default async function Page({ params }: { params: Promise<{ id: string }> }) { return <Guide id={(await params).id} />; }
