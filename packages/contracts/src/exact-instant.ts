/** Compare RFC3339 instants without discarding fractional precision beyond milliseconds. */
export function exactInstantParts(value:string,errorCode="INVALID_EXACT_INSTANT"):[number,string]{
 const m=value.match(/^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$/);
 if(!m)throw new Error(errorCode);
 const [year,month,day,hour,minute,second]=m.slice(1,7).map(Number);
 const leap=year%4===0&&(year%100!==0||year%400===0);
 const days=[31,leap?29:28,31,30,31,30,31,31,30,31,30,31];
 const offset=m[8];
 if(year<1||month<1||month>12||day<1||day>days[month-1]||hour>23||minute>59||second>59||
  (offset!=="Z"&&(Number(offset.slice(1,3))>23||Number(offset.slice(4,6))>59)))throw new Error(errorCode);
 const ms=Date.parse(value);if(!Number.isFinite(ms))throw new Error(errorCode);
 return [ms,((m[7]??"")+"000000000").slice(3,9)];
}
export function compareExactInstants(a:string,b:string,errorCode="INVALID_EXACT_INSTANT"):number{
 const x=exactInstantParts(a,errorCode),y=exactInstantParts(b,errorCode);return x[0]-y[0]||x[1].localeCompare(y[1]);
}
export function sameExactInstant(a:string,b:string):boolean{
 try{return compareExactInstants(a,b)===0;}catch{return false;}
}
