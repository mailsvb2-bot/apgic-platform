import {LiveEventPurchaseDetailView} from "../../../../src/live-event-purchase-detail";
export default async function Page({params}:{params:Promise<{holdID:string}>}){
 const {holdID}=await params;return <main><LiveEventPurchaseDetailView id={holdID}/></main>;
}
