// Render simulated Windows text over TwinFlow's actual shared panel artwork.
// For offline layout checks on a Mac. No networking or input handling.
import AppKit
struct Label:Decodable {let X,Y,W,H,Color,Size,Weight:Int;let Text:String;let Center:Bool}
for base in CommandLine.arguments.dropFirst() {
 let words=try JSONDecoder().decode([Label].self,from:Data(contentsOf:URL(fileURLWithPath:base+".json")))
 let image=NSBitmapImageRep(data:try Data(contentsOf:URL(fileURLWithPath:base+".png")))!
 NSGraphicsContext.saveGraphicsState()
 NSGraphicsContext.current=NSGraphicsContext(bitmapImageRep:image)
 for word in words {
 let style=NSMutableParagraphStyle()
 style.alignment=word.Center ? .center : .left
 style.lineBreakMode = .byTruncatingTail
 let c=word.Color
 let color=NSColor(srgbRed:CGFloat((c>>16)&255)/255,green:CGFloat((c>>8)&255)/255,blue:CGFloat(c&255)/255,alpha:1)
 let font=NSFont.systemFont(ofSize:CGFloat(word.Size*2),weight:word.Weight>=550 ? .semibold : .regular)
 let attrs:[NSAttributedString.Key:Any]=[.font:font,.foregroundColor:color,.paragraphStyle:style]
 let h=ceil((word.Text as NSString).size(withAttributes:attrs).height)
 (word.Text as NSString).draw(in:NSRect(x:CGFloat(word.X*2),y:CGFloat(image.pixelsHigh-word.Y*2-word.H)-h/2,width:CGFloat(word.W*2),height:h+1),withAttributes:attrs)
 }
 NSGraphicsContext.restoreGraphicsState()
 try image.representation(using:.png,properties:[:])!.write(to:URL(fileURLWithPath:base+"-preview.png"))
}
