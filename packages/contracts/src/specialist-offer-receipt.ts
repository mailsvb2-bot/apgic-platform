const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export type SpecialistOffer={id:string;product_id:string;topic_id:string;price_minor:number;currency:"RUB";state:"ACTIVE"|"PAUSED"};
export type SpecialistOfferIntent={owner:string;key:string;product_id:string;topic_id:string;price_minor:number};
type Receipt={identity_id:string;request_id?:string;offer:SpecialistOffer};
export type SpecialistOfferRequest=(path:string,body:unknown|undefined,headers:Record<string,string>)=>Promise<unknown>;
const base="/v1/specialist/offers";
const header="X-Specialist-Schedule-Identity";
function validOffer(value:unknown):value is SpecialistOffer{
 const x=value as SpecialistOffer;return !!x&&uuid.test(x.id)&&uuid.test(x.product_id)&&typeof x.topic_id==="string"&&x.topic_id.length>0&&Number.isSafeInteger(x.price_minor)&&x.price_minor>0&&x.price_minor<=10000000000&&x.currency==="RUB"&&["ACTIVE","PAUSED"].includes(x.state);
}
export function specializeOfferIntent(owner:string,key:string,product:string,topic:string,price:number):SpecialistOfferIntent{
 if(![owner,key,product].every(x=>uuid.test(x))||!topic||!Number.isSafeInteger(price)||price<1||price>10000000000)throw Error("Укажите подтверждённого владельца, продукт, направление и цену.");
 return {owner,key,product_id:product,topic_id:topic,price_minor:price};
}
export function requireSpecialistOfferReceipt(raw:unknown,owner:string,expected?:SpecialistOffer,intent?:SpecialistOfferIntent):SpecialistOffer{
 const row=raw as Receipt,x=row?.offer;
 if(!row||row.identity_id!==owner||!validOffer(x)||(expected&&(x.id!==expected.id||x.product_id!==expected.product_id||x.topic_id!==expected.topic_id||x.price_minor!==expected.price_minor))||(intent&&(row.request_id!==intent.key||x.product_id!==intent.product_id||x.topic_id!==intent.topic_id||x.price_minor!==intent.price_minor)))throw Error("Точное предложение не подтверждено сервером.");
 return x;
}
function denied(e:unknown){return [401,403].includes((e as {status?:number})?.status??0)}
export async function confirmSpecialistOffer(request:SpecialistOfferRequest,intent:SpecialistOfferIntent,current:()=>boolean,readOnly=false){
 if(!current())return null;
 let failure:unknown;
 if(!readOnly){const {owner,key,...body}=intent;try{requireSpecialistOfferReceipt(await request(base+"/confirmed-owner",body,{[header]:owner,"Idempotency-Key":key}),owner,undefined,intent)}catch(e){if(denied(e))throw e;failure=e;}}
 if(!current())return null;
 try{return requireSpecialistOfferReceipt(await request(base+"/confirmed-owner?request_id="+encodeURIComponent(intent.key),undefined,{[header]:intent.owner}),intent.owner,undefined,intent)}
 catch(e){if(denied(e))throw e;if(failure&&[400,409,422].includes((failure as {status?:number})?.status??0)&&(e as {status?:number})?.status===404)throw failure;throw e}
}
export async function confirmSpecialistOfferPause(request:SpecialistOfferRequest,owner:string,expected:SpecialistOffer,current:()=>boolean,readOnly=false){
 if(!current()||!validOffer(expected))return null;
 const path=base+"/"+encodeURIComponent(expected.id);
 if(!readOnly)try{requireSpecialistOfferReceipt(await request(path+"/pause/confirmed-owner",{},{[header]:owner}),owner,expected)}catch(e){if(denied(e))throw e}
 if(!current())return null;
 return requireSpecialistOfferReceipt(await request(path+"/confirmed-owner",undefined,{[header]:owner}),owner,expected);
}
