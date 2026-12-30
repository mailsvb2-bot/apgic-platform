import type {SpecialistPublicDetails as Details,OwnedSpecialistPublicDetails} from "./generated/apgic-v1";
export type OwnedPublicDetails=OwnedSpecialistPublicDetails;
const uuid=/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
const languageCodes=new Set(["ru","en","de","fr","es","it","pt","zh","ar","kk","uz"]);
export const specialistDetailsPath="/v1/specialist/public-details/confirmed-owner";
export const specialistDetailsIdentityHeader="X-Specialist-Details-Identity";
function normalizeList(raw:readonly string[],count:number,length:number,lower=false){
 if(!Array.isArray(raw)||raw.length>count)throw Error("Проверьте количество полей.");
 const seen=new Set<string>(),result:string[]=[];
 for(const text of raw){
  if(typeof text!=="string")throw Error("Проверьте поля анкеты.");
  const value=text.trim(),key=value.toLowerCase();
  if(!value||Array.from(value).length>length||/[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/.test(value))throw Error("Проверьте поля анкеты.");
  if(!seen.has(key)){seen.add(key);result.push(lower?key:value);}
 }
 return result;
}
export function normalizeSpecialistDetails(input:Details):Details{
 if(typeof input.headline!=="string"||typeof input.about!=="string"||!Number.isSafeInteger(input.experience_years)||input.experience_years<0||input.experience_years>75)throw Error("Проверьте описание и стаж.");
 const headline=input.headline.trim(),about=input.about.trim();
 if(Array.from(headline).length>120||Array.from(about).length>3000||/[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/.test(headline+about))throw Error("Проверьте описание.");
 const languages=normalizeList(input.languages,8,16,true);
 if(!languages.length)languages.push("ru");
 if(languages.some(lang=>!languageCodes.has(lang)))throw Error("Укажите поддерживаемые языки (например, ru, en, de).");
 return {headline,about,experience_years:input.experience_years,languages,limitations:normalizeList(input.limitations,12,180)};
}
export function sameSpecialistDetails(a:Details,b:Details){
 return a.headline===b.headline&&a.about===b.about&&a.experience_years===b.experience_years&&JSON.stringify(a.languages)===JSON.stringify(b.languages)&&JSON.stringify(a.limitations)===JSON.stringify(b.limitations);
}
export function requireOwnedPublicDetails(value:unknown,owner:string,profile:string):OwnedPublicDetails{
 const row=value as OwnedPublicDetails|null;
 if(!row||!uuid.test(owner)||!uuid.test(profile)||row.identity_id!==owner||row.profile_id!==profile||!(/^[a-f0-9]{64}$/.test(row.revision??"")))throw Object.assign(Error("Кабинет специалиста изменился."),{status:403});
 if(!row.details||!sameSpecialistDetails(row.details,normalizeSpecialistDetails(row.details)))throw Error("Сервер не подтвердил точную анкету.");
 return row;
}
export async function saveOwnedPublicDetails(basis:OwnedPublicDetails,draft:Details,current:()=>boolean,read:()=>Promise<OwnedPublicDetails>,update:(basis:OwnedPublicDetails,draft:Details)=>Promise<unknown>){
 const desired=normalizeSpecialistDetails(draft);
 const scoped=async()=>{if(!current())return null;const fresh=await read();if(!current())return null;return requireOwnedPublicDetails(fresh,basis.identity_id,basis.profile_id);};
 const before=await scoped();if(!before)return null;
 if(before.revision!==basis.revision||!sameSpecialistDetails(before.details,basis.details))return {snapshot:before,confirmed:false,conflict:true};
 if(sameSpecialistDetails(before.details,desired))return {snapshot:before,confirmed:true,conflict:false};
 let conflicted=false;
 try{await update(before,desired);}
 catch(error){
  if(!current())return null;
  const status=(error as {status?:number})?.status;
  if(status===401||status===403)throw error;
  conflicted=status===409;
 }
 const after=await scoped();if(!after)return null;
 return {snapshot:after,confirmed:!conflicted&&sameSpecialistDetails(after.details,desired),conflict:conflicted||!sameSpecialistDetails(after.details,desired)&&after.revision!==before.revision};
}
