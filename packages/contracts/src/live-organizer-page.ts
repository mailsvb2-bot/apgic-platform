const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
export const organizerPageLimit=50;
export type OrganizerPosition={after:string;previous:string[];selected:string};
export type OrganizerEventIdentity={id:string;organization_id:string;starts_at:string};
export type OrganizerPage<T>={identity_id:string;organization_id:string;events:T[];page_limit:number;next_cursor?:string};
export const firstOrganizerPosition=():OrganizerPosition=>({after:"",previous:[],selected:""});
export function organizerPagePath(organization:string,position:OrganizerPosition=firstOrganizerPosition()){
 if(!uuid.test(organization)||(position.after&&!uuid.test(position.after))||(position.selected&&!uuid.test(position.selected))||(position.after&&position.selected))throw Error("Некорректная страница мероприятий.");
 const query=new URLSearchParams({limit:String(organizerPageLimit)});
 if(position.after)query.set("after",position.after);if(position.selected)query.set("selected",position.selected);
 return "/v1/organizations/"+encodeURIComponent(organization)+"/live-events/owner-v1?"+query;
}
export function requireOrganizerPage<T extends OrganizerEventIdentity>(data:unknown,organization:string,expected?:string,selected=""):OrganizerPage<T>{
 const row=data as OrganizerPage<T>|null;
 if(!row||!uuid.test(row.identity_id)||row.organization_id!==organization||(expected&&row.identity_id!==expected)||row.page_limit!==organizerPageLimit||!Array.isArray(row.events)||row.events.length>organizerPageLimit)throw Error("Владелец и страница мероприятий не подтверждены.");
 const seen=new Set<string>();let previous:T|undefined;
 for(const event of row.events){
  if(!event||!uuid.test(event.id)||event.organization_id!==organization||seen.has(event.id)||!Number.isFinite(Date.parse(event.starts_at))||previous&&(Date.parse(previous.starts_at)<Date.parse(event.starts_at)||previous.starts_at===event.starts_at&&previous.id>=event.id))throw Error("Список мероприятий не подтверждён.");
  previous=event;seen.add(event.id);
 }
 if(selected&&(row.events.length!==1||row.events[0].id!==selected||row.next_cursor!==undefined))throw Error("Выбранное мероприятие не подтверждено.");
 if(row.next_cursor!==undefined&&(row.events.length!==organizerPageLimit||row.next_cursor!==row.events.at(-1)?.id))throw Error("Продолжение списка не подтверждено.");
 return row;
}
