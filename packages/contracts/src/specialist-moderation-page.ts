import type {SpecialistModerationPage} from "./generated/apgic-v1";

const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const cursor=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}:[1-9][0-9]{0,18}$/;
export function moderationQueuePath(after?:string):string{
 if(after!==undefined&&!cursor.test(after))throw new Error("Недопустимая страница очереди.");
 return "/v1/admin/specialists/pending"+(after?"?after="+encodeURIComponent(after):"");
}
export function readModerationPage(value:unknown,after?:string):SpecialistModerationPage{
 if(!value||typeof value!=="object")throw new Error("Очередь не подтверждена сервером.");
 const page=value as SpecialistModerationPage;
 if(!Array.isArray(page.profiles)||page.profiles.length>50)throw new Error("Очередь не подтверждена сервером.");
 const seen=new Set<string>();
 for(const profile of page.profiles){
  if(!profile||typeof profile.id!=="string"||!uuid.test(profile.id)||seen.has(profile.id)||typeof profile.identity_id!=="string"||!uuid.test(profile.identity_id)||typeof profile.display_name!=="string"||typeof profile.profession_code!=="string"||typeof profile.profile_complete!=="boolean"||!["PENDING","MANUAL_REVIEW","APPROVED","REJECTED"].includes(profile.review_state)||!Array.isArray(profile.evidence))throw new Error("Очередь не подтверждена сервером.");
  for(const entry of profile.evidence){
   if(!entry||typeof entry.id!=="string"||!uuid.test(entry.id)||typeof entry.reference!=="string"||typeof entry.kind!=="string"||typeof entry.topic_id!=="string"||typeof entry.state!=="string")throw new Error("Доказательства не подтверждены сервером.");
  }
  seen.add(profile.id);
 }
 if(page.next_cursor!==undefined&&(typeof page.next_cursor!=="string"||!cursor.test(page.next_cursor)||page.profiles.length!==50||!page.next_cursor.startsWith(page.profiles.at(-1)?.id+":")||page.next_cursor===after))throw new Error("Продолжение очереди не подтверждено.");
 return page;
}
