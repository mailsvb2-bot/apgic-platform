export type Hold={id:string;booking_id:string;booking_state:string;expires_at:string};
export type Entry={request:{id:string;mode:"SPECIFIC"|"EARLIER";before:string;booking_id?:string;rescheduled?:boolean;availability_notified_at?:string};candidates:{slot:{id:string;starts_at:string};price_minor:number;currency:string;display_name:string}[];hold?:Hold};
export function validHold(h:unknown):h is Hold{
  if(!h||typeof h!=="object")return false;
  const v=h as Hold;
  return typeof v.id==="string"&&!!v.id&&typeof v.booking_id==="string"&&!!v.booking_id&&["HELD","PENDING_PAYMENT","CONFIRMED"].includes(v.booking_state)&&Number.isFinite(Date.parse(v.expires_at));
}
export function validEntries(value:unknown):value is {entries:Entry[]}{
  if(!value||typeof value!=="object")return false;
  const entries=(value as {entries?:Entry[]}).entries;
  return Array.isArray(entries)&&entries.every(e=>e&&e.request&&typeof e.request.id==="string"&&["SPECIFIC","EARLIER"].includes(e.request.mode)&&Number.isFinite(Date.parse(e.request.before))&&Array.isArray(e.candidates)&&e.candidates.every(c=>c&&c.slot&&typeof c.slot.id==="string"&&Number.isFinite(Date.parse(c.slot.starts_at))&&Number.isSafeInteger(c.price_minor)&&c.price_minor>0&&c.currency==="RUB"&&typeof c.display_name==="string")&&(!e.hold||validHold(e.hold)));
}
