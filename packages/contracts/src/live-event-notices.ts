import type {LiveEventNotice} from "./generated/apgic-v1";
const purposes=["LIVE_EVENT_REGISTERED","LIVE_EVENT_REMINDER","LIVE_EVENT_CANCELLED","LIVE_EVENT_REFUND_REQUESTED","LIVE_EVENT_REFUND_CONFIRMED"];
const codes=["PT24H","PT2H","PT15M","AT_START"];
export function requireLiveEventNotices(raw:unknown):LiveEventNotice[]{
 if(raw===undefined)return [];
 if(!Array.isArray(raw)||raw.length>12)throw new Error("LIVE_EVENT_NOTICE_INVALID");
 return raw.map(value=>{
  if(!value||typeof value!=="object"||!purposes.includes(value.purpose)||value.state!=="TRANSPORT_NOT_CONFIGURED"
   ||typeof value.created_at!=="string"||!Number.isFinite(Date.parse(value.created_at))
   ||(value.purpose==="LIVE_EVENT_REMINDER"?!codes.includes(value.reminder_code):value.reminder_code!==undefined))throw new Error("LIVE_EVENT_NOTICE_INVALID");
  return value as LiveEventNotice;
 });
}
export function liveEventNoticeLine(notice:LiveEventNotice):string{
 const reminders:Record<string,string>={PT24H:"за 24 часа",PT2H:"за 2 часа",PT15M:"за 15 минут",AT_START:"к началу"};
 const message=notice.purpose==="LIVE_EVENT_REGISTERED"?"Уведомление о регистрации создано.":notice.purpose==="LIVE_EVENT_CANCELLED"?"Уведомление об отмене мероприятия создано.":notice.purpose==="LIVE_EVENT_REFUND_REQUESTED"?"Уведомление о запросе возврата создано.":notice.purpose==="LIVE_EVENT_REFUND_CONFIRMED"?"Уведомление о подтверждённом возврате создано.":"Напоминание "+reminders[notice.reminder_code??""]+" создано.";
 return message+" Внешняя доставка не настроена.";
}
