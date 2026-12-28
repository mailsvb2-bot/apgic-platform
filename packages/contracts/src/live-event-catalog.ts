import type {LiveEvent} from "./r9-live-events.ts";

import type {PublicLiveEventCatalogPage} from "./generated/apgic-v1";

export type LiveEventCatalogPage=PublicLiveEventCatalogPage;
const cursorPattern=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
export function readLiveEventCatalogPage(value:unknown, previous:LiveEvent[]=[]):LiveEventCatalogPage{
 if(!value||typeof value!=="object")throw new Error("Invalid catalog");
 const page=value as LiveEventCatalogPage;
 if(!Array.isArray(page.events)||page.events.length>100)throw new Error("Invalid catalog");
 const seen=new Set(previous.map(event=>event.id));
 for(const event of page.events){
  if(!event||typeof event.id!=="string"||!event.id||seen.has(event.id)||!Number.isFinite(Date.parse(event.starts_at)))throw new Error("Invalid or changed catalog");
  seen.add(event.id);
 }
 if(page.next_cursor!==undefined&&(!cursorPattern.test(page.next_cursor)||page.events.length!==100||page.events.at(-1)?.id!==page.next_cursor))throw new Error("Invalid continuation");
 return page;
}
export function liveEventCatalogPath(after?:string):string{
 if(after!==undefined&&!cursorPattern.test(after))throw new Error("Invalid continuation");
 return "/v1/live-events"+(after?"?after="+encodeURIComponent(after):"");
}
