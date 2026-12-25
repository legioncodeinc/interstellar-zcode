#import <Cocoa/Cocoa.h>
#import <math.h>

extern void ISAction(char *, char *, char *, unsigned long long);

// Coordinates are in AppKit points. The approved artwork is at 2x.
static const CGFloat panelWidth = 363, panelHeight = 447;
static NSColor *ink(void) { return [NSColor colorWithWhite:0.985 alpha:1]; }
static NSColor *green(void) { return [NSColor colorWithSRGBRed:.25 green:.90 blue:.40 alpha:1]; }
static NSColor *white(CGFloat alpha) { return [NSColor colorWithWhite:1 alpha:alpha]; }
static NSColor *signalColor(NSString *state) {
    if ([state isEqual:@"ready"]) return green();
    if ([state isEqual:@"error"] || [state isEqual:@"offline"]) return NSColor.systemRedColor;
    if ([state isEqual:@"recovering"] || [state isEqual:@"starting"]) return NSColor.systemOrangeColor;
    if ([state isEqual:@"busy"] || [state isEqual:@"running"]) return NSColor.systemBlueColor;
    return white(.36);
}

static void dot(CGFloat x, CGFloat y, CGFloat radius, NSColor *color) {
    [color setFill];
    [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(x-radius,y-radius,radius*2,radius*2)] fill];
}

static void stroke(NSBezierPath *p, CGFloat weight, NSColor *color) {
    [color setStroke];
    p.lineCapStyle=NSLineCapStyleRound;
    p.lineJoinStyle=NSLineJoinStyleRound;
    p.lineWidth=weight;
    [p stroke];
}

static void line(CGFloat x, CGFloat y, CGFloat u, CGFloat v, CGFloat width, NSColor *color) {
    NSBezierPath *p=[NSBezierPath bezierPath];
    [p moveToPoint:NSMakePoint(x,y)];
    [p lineToPoint:NSMakePoint(u,v)];
    stroke(p,width,color);
}

static void label(NSString *text, NSRect box, CGFloat size, NSFontWeight weight, NSColor *color, NSTextAlignment align) {
    if (![text isKindOfClass:NSString.class]) return;
    NSMutableParagraphStyle *style=[[[NSMutableParagraphStyle alloc] init] autorelease];
    style.alignment=align;
    style.lineBreakMode=NSLineBreakByTruncatingTail;
    NSDictionary *attrs=@{NSFontAttributeName:[NSFont systemFontOfSize:size weight:weight],
        NSForegroundColorAttributeName:color, NSParagraphStyleAttributeName:style};
    CGFloat h=ceil([text sizeWithAttributes:attrs].height);
    box.origin.y=round(NSMidY(box)-h/2);
    box.size.height=h+1;
    [text drawInRect:box withAttributes:attrs];
}

static void shape(NSRect rect, CGFloat radius, NSColor *top, NSColor *bottom, NSColor *border) {
    NSBezierPath *p=[NSBezierPath bezierPathWithRoundedRect:rect xRadius:radius yRadius:radius];
    NSGradient *g=[[[NSGradient alloc] initWithStartingColor:top endingColor:bottom] autorelease];
    [g drawInBezierPath:p angle:90];
    stroke(p,.5,border);
}

// The status image is a template. AppKit supplies the tint for the active
// menu bar. Rotate only the satellite position, never the planet or ring.
static NSImage *orbit(NSString *mode, NSTimeInterval t, BOOL reduce) {
    BOOL working=[mode isEqual:@"working"], recovering=[mode isEqual:@"recovering"];
    BOOL paused=[mode isEqual:@"paused"], error=[mode isEqual:@"error"];
    if (reduce) t=0;
    NSImage *image=[NSImage imageWithSize:NSMakeSize(20,18) flipped:NO drawingHandler:^BOOL(NSRect rect) {
        NSColor *black=NSColor.blackColor;
        stroke([NSBezierPath bezierPathWithOvalInRect:NSMakeRect(4,3,12,12)],1,black);
        [NSGraphicsContext saveGraphicsState];
        NSAffineTransform *tr=[NSAffineTransform transform];
        [tr translateXBy:10 yBy:9];
        [tr rotateByDegrees:26];
        [tr concat];
        NSBezierPath *ring=[NSBezierPath bezierPath];
        for (int i=0; i<=100; i++) {
            CGFloat a=2*M_PI*i/100;
            NSPoint p=NSMakePoint(9*cos(a),1.6*sin(a));
            if (i==0 || (p.y>0 && fabs(p.x)<5.9) || ((paused||error) && fabs(p.x)<4.05))
                [ring moveToPoint:p];
            else [ring lineToPoint:p];
        }
        stroke(ring,1,black);
        if (!paused && !error) {
            CGFloat a=working ? t*M_PI/4 : 0;
            CGFloat opacity=recovering && !reduce ? .64+.36*cos(t*M_PI) : 1;
            dot(9*cos(a),1.6*sin(a),recovering?2.25:1.95,[black colorWithAlphaComponent:opacity]);
        }
        [NSGraphicsContext restoreGraphicsState];
        if (paused) {
            line(8.4,6.6,8.4,11.4,1.5,black);
            line(11.6,6.6,11.6,11.4,1.5,black);
        } else if (error) {
            line(10,8.5,10,12.3,1.65,black);
            dot(10,6.0,1,black);
        }
        return YES;
    }];
    image.template=YES;
    return image;
}

// The role marks use the same 16 point drawing cell and rounded hairlines.
static void mark(NSInteger index, CGFloat x, CGFloat y) {
    [NSGraphicsContext saveGraphicsState];
    NSAffineTransform *tr=[NSAffineTransform transform];
    [tr translateXBy:x yBy:y];
    [tr concat];
    NSBezierPath *p=[NSBezierPath bezierPath];
#define M(a,b) [p moveToPoint:NSMakePoint(a,b)]
#define L(a,b) [p lineToPoint:NSMakePoint(a,b)]
#define C(a,b,c,d,e,f) [p curveToPoint:NSMakePoint(e,f) controlPoint1:NSMakePoint(a,b) controlPoint2:NSMakePoint(c,d)]
    switch (index) {
        case 0:
            M(0,-7); L(6.5,-3.5); L(6.5,3.5); L(0,7); L(-6.5,3.5); L(-6.5,-3.5); [p closePath];
            M(-6.5,-3.5); L(0,0); L(6.5,-3.5); M(0,0); L(0,7); break;
        case 1:
            dot(0,-2.5,1.2,ink()); M(0,-2.5); L(0,7);
            M(-3,-5); C(-4.4,-3.8,-4.4,-1.2,-3,0); M(3,-5); C(4.4,-3.8,4.4,-1.2,3,0);
            M(-5.2,-7); C(-7.5,-4.5,-7.5,-.5,-5.2,2); M(5.2,-7); C(7.5,-4.5,7.5,-.5,5.2,2); break;
        case 2:
            M(0,-6.5); L(7,-3); L(0,.6); L(-7,-3); [p closePath];
            M(-7,0); L(0,3.6); L(7,0); M(-7,3); L(0,6.6); L(7,3); break;
        case 3:
            M(0,-7); C(1,-3,3,-1,7,0); C(3,1,1,3,0,7); C(-1,3,-3,1,-7,0); C(-3,-1,-1,-3,0,-7); break;
        case 4:
            M(1,-6.5); C(-8,-5.5,-7,6.5,1,6.5); C(4,6.5,6,5,7,3);
            C(1,5,-4,-1,1,-6.5); break;
        case 5:
            M(0,-7); L(5.9,-3.5); L(6,3); L(0,7); L(-6,3); L(-5.9,-3.5); [p closePath]; break;
        case 6:
            [p appendBezierPathWithOvalInRect:NSMakeRect(-6,-6,12,12)];
            M(-7.5,0); L(-4,0); M(7.5,0); L(4,0); M(0,-7.5); L(0,-4); M(0,7.5); L(0,4);
            dot(0,0,1,ink()); break;
        case 7:
            M(0,0); C(-10,-11,-10,11,0,0); C(10,-11,10,11,0,0); break;
        case 8:
            M(-1,7); L(-2.7,1); C(-3.4,-3,-1.3,-5.6,0,-7);
            C(1.3,-5.6,3.4,-3,2.7,1); L(1,7); [p closePath];
            M(-3,0); L(-6.5,5.5); L(-2,5); M(3,0); L(6.5,5.5); L(2,5);
            M(-1,-2); C(-.6,-2.5,.6,-2.5,1,-2); break;
        case 9:
            M(-8,5); L(-3.6,-2.5); L(-1.3,0); L(2.2,-5.5); L(8,5); [p closePath]; break;
    }
#undef M
#undef L
#undef C
    stroke(p,1,ink());
    [NSGraphicsContext restoreGraphicsState];
}

static void symbol(NSString *name, NSRect box) {
    NSImage *symbol=[NSImage imageWithSystemSymbolName:name accessibilityDescription:nil];
    NSImage *tinted=[[[NSImage alloc] initWithSize:box.size] autorelease];
    [tinted lockFocus];
    [symbol drawInRect:(NSRect){NSZeroPoint,box.size}];
    [ink() setFill];
    NSRectFillUsingOperation((NSRect){NSZeroPoint,box.size}, NSCompositingOperationSourceIn);
    [tinted unlockFocus];
    [tinted drawInRect:box fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1 respectFlipped:YES hints:nil];
}

static void counter(NSNumber *number, NSString *title, CGFloat x, CGFloat w) {
    NSString *digits=number.stringValue ?: @"0";
    NSFont *font=[NSFont systemFontOfSize:15 weight:NSFontWeightBold];
    CGFloat n=ceil([digits sizeWithAttributes:@{NSFontAttributeName:font}].width);
    CGFloat t=ceil([title sizeWithAttributes:@{NSFontAttributeName:[NSFont systemFontOfSize:11.5]}].width);
    CGFloat left=x+MAX(0,(w-n-t-4)/2);
    label(digits,NSMakeRect(left,89,n+1,23),15,NSFontWeightBold,ink(),NSTextAlignmentLeft);
    label(title,NSMakeRect(left+n+4,89,MIN(w-n-4,t+1),23),11.25,NSFontWeightRegular,ink(),NSTextAlignmentLeft);
}

@interface ISHit : NSButton
@property(nonatomic,assign) BOOL inside;
@end

@implementation ISHit
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    for (NSTrackingArea *area in [[self.trackingAreas copy] autorelease]) {
        if (area.owner==self) [self removeTrackingArea:area];
    }
    NSTrackingArea *area=[[[NSTrackingArea alloc] initWithRect:NSZeroRect
        options:NSTrackingMouseEnteredAndExited|NSTrackingActiveAlways|NSTrackingInVisibleRect
        owner:self userInfo:nil] autorelease];
    [self addTrackingArea:area];
}
- (void)mouseEntered:(NSEvent *)event { self.inside=YES; self.needsDisplay=YES; }
- (void)mouseExited:(NSEvent *)event { self.inside=NO; self.needsDisplay=YES; }
- (void)drawRect:(NSRect)rect {
    if (self.enabled && (self.inside || self.highlighted || self.window.firstResponder==self)) {
        [white(self.highlighted ? .18 : .08) setFill];
        [[NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:6 yRadius:6] fill];
    }
}
@end

@interface ISPanel : NSView
@property(nonatomic,retain) NSDictionary *snapshot;
@property(nonatomic,retain) NSDictionary *workspace;
@property(nonatomic,copy) NSString *selected;
@property(nonatomic,assign) NSPopover *popover;
@property(nonatomic,retain) NSImage *logo;
- (void)refresh:(NSDictionary *)data;
@end

static NSArray *rows(id value) { return [value isKindOfClass:NSArray.class] ? value : @[]; }
static NSRect crewBox(NSInteger i) { return NSMakeRect(15+(i%2)*171.5,152+(i/2)*23.25,162,23); }
static NSRect primaryBox(void) { return NSMakeRect(15.5,372.5,161.5,26.5); }
static NSRect recoveryBox(void) { return NSMakeRect(187,372.5,162,26.5); }

@implementation ISPanel
- (BOOL)isFlipped { return YES; }
- (instancetype)initWithFrame:(NSRect)frame {
    if ((self=[super initWithFrame:frame])) {
        NSString *path=[NSBundle.mainBundle pathForResource:@"Interstellar" ofType:@"icns"];
        self.logo=path ? [[[NSImage alloc] initWithContentsOfFile:path] autorelease] : NSApp.applicationIconImage;
        [self addHit:@"choose" box:NSMakeRect(15.5,52.5,333.5,28) title:@"Select workspace"];
        [self addHit:@"gear" box:NSMakeRect(325,13,26,26) title:@"Supervisor settings"];
        for (NSInteger i=0; i<10; ++i) [self addHit:@"open" box:crewBox(i) title:@"Unclaimed"].tag=i;
        [self addHit:@"primary" box:primaryBox() title:@"Start Crew"];
        [self addHit:@"recovery" box:recoveryBox() title:@"Pause Recovery"];
        [self addHit:@"bind" box:NSMakeRect(14,414,146,25) title:@"Bind Workspace"];
        [self addHit:@"logs" box:NSMakeRect(311,414,40,25) title:@"Logs"];
        [self refresh:@{}];
    }
    return self;
}
- (void)dealloc {
    [_snapshot release]; [_workspace release]; [_selected release]; [_logo release];
    [super dealloc];
}
- (ISHit *)addHit:(NSString *)action box:(NSRect)box title:(NSString *)title {
    ISHit *button=[[[ISHit alloc] initWithFrame:box] autorelease];
    button.bordered=NO;
    button.title=@"";
    button.toolTip=title;
    button.accessibilityLabel=title;
    button.identifier=action;
    button.target=self;
    button.action=@selector(click:);
    [self addSubview:button];
    return button;
}
- (BOOL)paused { return [self.snapshot[@"State"] isEqual:@"paused"]; }
- (BOOL)activeCrew { return [self.workspace[@"Owned"] integerValue]==10; }
- (BOOL)connected { return [self.snapshot[@"Connected"] boolValue]; }
- (void)refresh:(NSDictionary *)data {
    self.snapshot=data;
    NSArray *spaces=rows(data[@"Workspaces"]);
    NSDictionary *match=nil;
    for (NSDictionary *w in spaces) {
        if ([w[@"Key"] isEqual:self.selected]) { match=w; break; }
    }
    if (!match && spaces.count) {
        match=spaces.firstObject;
        self.selected=match[@"Key"];
    }
    self.workspace=match;
    NSArray *crew=rows(match[@"Crew"]);
    for (ISHit *b in self.subviews) {
        NSString *name=b.identifier, *hint=nil;
        if ([name isEqual:@"open"]) {
            NSDictionary *m=b.tag<crew.count ? crew[b.tag] : nil;
            b.enabled=[m[@"Owned"] boolValue] && self.connected;
            hint=m ? [NSString stringWithFormat:@"%@ · %@",m[@"Role"],m[@"State"]] : @"Unclaimed";
        } else if ([name isEqual:@"primary"]) {
            b.enabled=match && self.connected && ![data[@"Progress"] length];
            hint=self.activeCrew ? @"Test Crew" : @"Start Crew";
        } else if ([name isEqual:@"recovery"]) {
            hint=self.paused ? @"Resume Recovery" : @"Pause Recovery";
        } else if ([name isEqual:@"choose"]) {
            b.enabled=spaces.count>0;
            hint=match[@"Label"] ?: @"Choose workspace";
        }
        if (hint && ![hint isEqual:b.toolTip]) {
            b.toolTip=hint;
            b.accessibilityLabel=hint;
        }
    }
    self.needsDisplay=YES;
}
- (void)dispatch:(NSString *)action key:(NSString *)key member:(NSDictionary *)m {
    if (!action) return;
    [self.popover performClose:nil];
    ISAction((char *)action.UTF8String,(char *)(key ?: @"").UTF8String,
             (char *)[(m[@"Role"] ?: @"") UTF8String],[m[@"Generation"] unsignedLongLongValue]);
}
- (void)choose:(NSMenuItem *)sender {
    self.selected=sender.representedObject;
    [self refresh:self.snapshot];
}
- (void)command:(NSMenuItem *)sender {
    [self dispatch:sender.identifier key:sender.representedObject member:nil];
}
- (void)click:(ISHit *)button {
    NSString *op=button.identifier, *key=self.workspace[@"Key"];
    if ([op isEqual:@"choose"] || [op isEqual:@"gear"]) {
        NSMenu *menu=[[[NSMenu alloc] initWithTitle:@"Interstellar"] autorelease];
        menu.autoenablesItems=NO;
        if ([op isEqual:@"choose"]) {
            for (NSDictionary *w in rows(self.snapshot[@"Workspaces"])) {
                NSMenuItem *item=[menu addItemWithTitle:w[@"Label"] action:@selector(choose:) keyEquivalent:@""];
                item.target=self;
                item.representedObject=w[@"Key"];
                item.state=[self.selected isEqual:w[@"Key"]] ? NSControlStateValueOn : NSControlStateValueOff;
            }
        } else {
            NSArray *entries=@[@[@"summary",@"Supervisor Summary…"],@[@"workspace",@"Workspace Status…"],
                @[@"mail",@"Mailbox Status…"],@[@"check",@"Check Connections"],@[],
                @[@"start",@"Start Crew…"],@[@"test",@"Test Crew…"],@[],
                @[@"remove",@"Remove from Management…"],@[],@[@"quit",@"Quit Supervisor"]];
            for (NSArray *entry in entries) {
                if (!entry.count) { [menu addItem:NSMenuItem.separatorItem]; continue; }
                NSMenuItem *item=[menu addItemWithTitle:entry[1] action:@selector(command:) keyEquivalent:@""];
                item.target=self;
                item.identifier=entry[0];
                item.representedObject=key;
                if ([@[@"start",@"test",@"workspace",@"remove"] containsObject:entry[0]]) item.enabled=key!=nil;
            }
        }
        [menu popUpMenuPositioningItem:nil atLocation:NSMakePoint(NSMinX(button.frame),NSMaxY(button.frame)+2) inView:self];
        return;
    }
    NSDictionary *member=nil;
    if ([op isEqual:@"open"]) {
        NSArray *crew=rows(self.workspace[@"Crew"]);
        if (!key || button.tag>=crew.count) return;
        member=crew[button.tag];
        if (![member[@"Owned"] boolValue]) return;
    } else if ([op isEqual:@"primary"]) op=self.activeCrew ? @"test" : @"start";
    else if ([op isEqual:@"recovery"]) op=self.paused ? @"resume" : @"pause";
    [self dispatch:op key:key member:member];
}
- (void)drawRect:(NSRect)dirty {
    NSColor *base=[NSColor colorWithSRGBRed:.05 green:.07 blue:.108 alpha:.90];
    [base setFill];
    NSRectFillUsingOperation(self.bounds,NSCompositingOperationSourceOver);
    NSDictionary *w=self.workspace;
    NSColor *fg=ink();
    [self.logo drawInRect:NSMakeRect(13,10,36,36) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1 respectFlipped:YES hints:nil];
    label(@"Interstellar",NSMakeRect(56,10,164,32),17.5,NSFontWeightBold,fg,NSTextAlignmentLeft);
    dot(240,25.5,3.7,self.connected ? green() : NSColor.systemRedColor);
    label(self.connected ? @"Connected" : @"Offline",NSMakeRect(250,12,75,27),12,NSFontWeightRegular,fg,NSTextAlignmentLeft);
    symbol(@"gearshape",NSMakeRect(329,16,19,19));
    shape(NSMakeRect(15.5,52.5,333.5,28),6.5,white(.145),white(.13),white(.23));
    symbol(@"folder",NSMakeRect(25,59,18,15));
    label(w[@"Label"] ?: @"Choose workspace",NSMakeRect(51,52,268,28),13,NSFontWeightRegular,fg,NSTextAlignmentLeft);
    symbol(@"chevron.up.chevron.down",NSMakeRect(329,59,11,15));
    counter(w[@"Ready"],@"Ready",15,104);
    counter(w[@"Recovering"],@"Recovering",120,127);
    counter(@([w[@"PendingMail"] integerValue]+[w[@"PriorityMail"] integerValue]),@"Pending",247,113);
    for (NSNumber *x in @[@119.5,@246.75]) line(x.doubleValue,91.5,x.doubleValue,110.5,.6,white(.49));
    for (NSNumber *y in @[@122.75,@278.5,@360.5,@411]) line(16.5,y.doubleValue,348,y.doubleValue,.5,white(.32));
    label(@"Crew",NSMakeRect(16,128,66,23),13.5,NSFontWeightBold,fg,NSTextAlignmentLeft);
    label([NSString stringWithFormat:@"%ld/10",(long)[w[@"Owned"] integerValue]],NSMakeRect(288,128,61,23),12,NSFontWeightRegular,fg,NSTextAlignmentRight);
    label(self.snapshot[@"Progress"],NSMakeRect(68,128,219,23),11,NSFontWeightMedium,white(.8),NSTextAlignmentCenter);
    NSArray *crew=rows(w[@"Crew"]);
    for (NSInteger i=0; i<MIN(crew.count,10); i++) {
        NSDictionary *m=crew[i];
        NSRect box=crewBox(i);
        CGFloat left=box.origin.x, mid=NSMidY(box);
        dot(left+9.5,mid,3.4,signalColor(m[@"State"]));
        mark(i,left+32.5,mid);
        label(m[@"Role"],NSMakeRect(left+52,box.origin.y,108,23),12,NSFontWeightRegular,
            [m[@"Owned"] boolValue] ? fg : white(.5),NSTextAlignmentLeft);
    }
    if (!crew.count) label(@"Bind or choose a workspace",NSMakeRect(15,172,333,70),13,NSFontWeightRegular,white(.64),NSTextAlignmentCenter);
    symbol(@"clock",NSMakeRect(16,287,16.5,16.5));
    label(@"Recent handoffs",NSMakeRect(40.5,283,265,23),13.5,NSFontWeightBold,fg,NSTextAlignmentLeft);
    NSArray *recent=rows(w[@"Recent"]);
    if (!recent.count) label(@"No confirmed handoffs yet",NSMakeRect(41,307,280,23),11.5,NSFontWeightRegular,white(.64),NSTextAlignmentLeft);
    for (NSInteger i=0;i<MIN(2,recent.count);i++) {
        NSDictionary *h=recent[i];
        CGFloat y=318.5+i*23.5;
        line(24,y,27,y+3,1.45,green()); line(27,y+3,34,y-4,1.45,green());
        label([NSString stringWithFormat:@"%@ → %@",h[@"From"],h[@"To"]],NSMakeRect(48,y-12,189,24),12,NSFontWeightRegular,fg,NSTextAlignmentLeft);
        label(h[@"Age"],NSMakeRect(242,y-12,106,24),11.25,NSFontWeightRegular,fg,NSTextAlignmentRight);
    }
    BOOL available=w && self.connected && ![self.snapshot[@"Progress"] length];
    shape(primaryBox(),6.5,[NSColor colorWithSRGBRed:.19 green:.48 blue:.88 alpha:available?1:.44],
        [NSColor colorWithSRGBRed:.12 green:.36 blue:.75 alpha:available?1:.44],white(.2));
    shape(recoveryBox(),6.5,white(.28),white(.23),white(.18));
    NSColor *actionColor=available ? fg : white(.57);
    for (NSInteger i=0;i<2;i++) {
        CGFloat x=i==0 ? 67 : (self.paused ? 211 : 219);
        if (i==1 && !self.paused) {
            [fg setFill];
            for (int j=0;j<2;j++) [[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(x-4+j*6,380,2.6,10.5) xRadius:.7 yRadius:.7] fill];
        } else {
            NSBezierPath *p=[NSBezierPath bezierPath];
            [p moveToPoint:NSMakePoint(x-4,380.5)];
            [p lineToPoint:NSMakePoint(x+4,385.25)];
            [p lineToPoint:NSMakePoint(x-4,390)];
            [p closePath];
            NSColor *tint=i==0 ? actionColor : fg;
            [tint setFill]; [p fill]; stroke(p,.85,tint);
        }
    }
    label(self.activeCrew ? @"Test Crew" : @"Start Crew",NSMakeRect(81,372,90,27),12.25,NSFontWeightRegular,actionColor,NSTextAlignmentLeft);
    label(self.paused ? @"Resume Recovery" : @"Pause Recovery",NSMakeRect(self.paused?226:235,372,120,27),12.25,NSFontWeightRegular,fg,NSTextAlignmentLeft);
    line(20,427,29,427,1.1,fg); line(24.5,422.5,24.5,431.5,1.1,fg);
    label(@"Bind Workspace",NSMakeRect(40.5,415,191,23),11.5,NSFontWeightRegular,fg,NSTextAlignmentLeft);
    label(@"Logs",NSMakeRect(299,415,49,23),11.5,NSFontWeightRegular,
        [NSColor colorWithSRGBRed:.27 green:.68 blue:1 alpha:1],NSTextAlignmentRight);
}
@end

@interface ISStatus : NSObject
@property(nonatomic,retain) NSStatusItem *item;
@property(nonatomic,retain) NSPopover *popover;
@property(nonatomic,retain) ISPanel *panel;
@property(nonatomic,copy) NSString *mode;
@property(nonatomic,retain) NSTimer *timer;
@property(nonatomic,assign) BOOL reduced;
- (void)update:(NSDictionary *)snapshot;
@end

@implementation ISStatus
- (instancetype)init {
    if ((self=[super init])) {
        self.item=[NSStatusBar.systemStatusBar statusItemWithLength:30];
        self.item.button.target=self;
        self.item.button.action=@selector(toggle:);
        self.item.button.accessibilityLabel=@"Interstellar Supervisor";
        self.popover=[[[NSPopover alloc] init] autorelease];
        self.popover.behavior=NSPopoverBehaviorTransient;
        self.popover.appearance=[NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
        NSViewController *controller=[[[NSViewController alloc] init] autorelease];
        NSVisualEffectView *material=[[[NSVisualEffectView alloc] initWithFrame:NSMakeRect(0,0,panelWidth,panelHeight)] autorelease];
        material.material=NSVisualEffectMaterialPopover;
        material.blendingMode=NSVisualEffectBlendingModeBehindWindow;
        material.state=NSVisualEffectStateActive;
        self.panel=[[[ISPanel alloc] initWithFrame:material.bounds] autorelease];
        self.panel.popover=self.popover;
        [material addSubview:self.panel];
        controller.view=material;
        self.popover.contentViewController=controller;
        self.popover.contentSize=material.frame.size;
        [self update:@{@"Glyph":@"healthy"}];
    }
    return self;
}
- (void)toggle:(id)sender {
    if (self.popover.shown) [self.popover performClose:nil];
    else {
        [NSApp activateIgnoringOtherApps:YES];
        [self.popover showRelativeToRect:self.item.button.bounds ofView:self.item.button preferredEdge:NSRectEdgeMinY];
        [self.panel.window makeFirstResponder:nil];
    }
}
- (void)drawOrbit:(NSTimer *)timer {
    self.item.button.image=orbit(self.mode,NSProcessInfo.processInfo.systemUptime,self.reduced);
}
- (void)update:(NSDictionary *)snapshot {
    [self.panel refresh:snapshot];
    NSString *mode=snapshot[@"Glyph"];
    BOOL reduce=NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion;
    if ([mode isEqual:self.mode] && reduce==self.reduced) return;
    self.mode=mode;
    self.reduced=reduce;
    self.popover.animates=!reduce;
    self.item.button.toolTip=[NSString stringWithFormat:@"Interstellar Supervisor · %@",mode];
    [self.timer invalidate];
    self.timer=nil;
    [self drawOrbit:nil];
    if (!reduce && ([mode isEqual:@"working"] || [mode isEqual:@"recovering"])) {
        self.timer=[NSTimer timerWithTimeInterval:.05 target:self selector:@selector(drawOrbit:) userInfo:nil repeats:YES];
        [NSRunLoop.mainRunLoop addTimer:self.timer forMode:NSRunLoopCommonModes];
    }
}
- (void)dealloc {
    [_item release]; [_popover release]; [_panel release]; [_mode release]; [_timer release];
    [super dealloc];
}
@end

static ISStatus *status;
void ISUpdate(const char *raw) {
    @autoreleasepool {
        NSData *data=[NSData dataWithBytes:raw length:strlen(raw)];
        NSDictionary *snapshot=[NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
        if (snapshot) dispatch_async(dispatch_get_main_queue(), ^{ [status update:snapshot]; });
    }
}

void ISQuit(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp stop:nil];
        [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined
            location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil
            subtype:0 data1:0 data2:0] atStart:NO];
    });
}

void ISRun(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        status=[[ISStatus alloc] init];
        [NSApp run];
        [status.timer invalidate];
        [NSStatusBar.systemStatusBar removeStatusItem:status.item];
        [status release];
        status=nil;
    }
}
