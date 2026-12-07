class Venue {
  final int id;
  final String name;
  final String address;
  final String iconType;
  final int advanceDay;
  final int advanceNum;
  final bool favorite;

  const Venue({
    required this.id,
    required this.name,
    this.address = '',
    this.iconType = '',
    this.advanceDay = 7,
    this.advanceNum = 8,
    this.favorite = false,
  });

  factory Venue.fromJson(Map<String, dynamic> j) => Venue(
        id: (j['id'] as num?)?.toInt() ?? 0,
        name: (j['name'] as String?) ?? '',
        address: (j['address'] as String?) ?? '',
        iconType: (j['iconType'] as String?) ?? '',
        advanceDay: (j['advanceDay'] as num?)?.toInt() ?? 7,
        advanceNum: (j['advanceNum'] as num?)?.toInt() ?? 8,
        favorite: (j['favorite'] as bool?) ?? false,
      );

  Venue copyWith({bool? favorite}) => Venue(
        id: id,
        name: name,
        address: address,
        iconType: iconType,
        advanceDay: advanceDay,
        advanceNum: advanceNum,
        favorite: favorite ?? this.favorite,
      );
}

class AreaSlot {
  final int areaDetailId;
  final String areaName;
  final int stockId;
  final String timeSlot;
  final double price;
  final String date;
  final int allCount;
  final int usingNum;
  final int surplus;
  final String serviceId;

  const AreaSlot({
    required this.areaDetailId,
    required this.areaName,
    required this.stockId,
    required this.timeSlot,
    required this.price,
    required this.date,
    this.allCount = 1,
    this.usingNum = 0,
    this.surplus = 0,
    this.serviceId = '',
  });

  bool get isAvailable => surplus > 0;
  String get uniqueKey => '$stockId:$areaDetailId';

  factory AreaSlot.fromJson(Map<String, dynamic> j) => AreaSlot(
        areaDetailId: (j['areaDetailId'] as num?)?.toInt() ?? 0,
        areaName: (j['areaName'] as String?) ?? '预订',
        stockId: (j['stockId'] as num?)?.toInt() ?? 0,
        timeSlot: (j['timeSlot'] as String?) ?? '',
        price: (j['price'] as num?)?.toDouble() ?? 0.0,
        date: (j['date'] as String?) ?? '',
        allCount: (j['allCount'] as num?)?.toInt() ?? 1,
        usingNum: (j['usingNum'] as num?)?.toInt() ?? 0,
        surplus: (j['surplus'] as num?)?.toInt() ?? 0,
        serviceId: (j['serviceId'] as String?) ?? '',
      );

  Map<String, dynamic> toJson() => {
        'areaDetailId': areaDetailId,
        'areaName': areaName,
        'stockId': stockId,
        'timeSlot': timeSlot,
        'price': price,
        'date': date,
        'allCount': allCount,
        'usingNum': usingNum,
        'surplus': surplus,
        'serviceId': serviceId,
      };
}

class CaptchaData {
  final String id;
  final String backgroundImage;
  final String sliderImage;
  final int bgWidth;
  final int bgHeight;
  final int sliderWidth;
  final int sliderHeight;

  const CaptchaData({
    required this.id,
    required this.backgroundImage,
    required this.sliderImage,
    required this.bgWidth,
    required this.bgHeight,
    required this.sliderWidth,
    required this.sliderHeight,
  });

  factory CaptchaData.fromJson(Map<String, dynamic> j) => CaptchaData(
        id: (j['id'] as String?) ?? '',
        backgroundImage: (j['backgroundImage'] as String?) ?? '',
        sliderImage: (j['sliderImage'] as String?) ?? '',
        bgWidth: (j['bgWidth'] as num?)?.toInt() ?? 0,
        bgHeight: (j['bgHeight'] as num?)?.toInt() ?? 0,
        sliderWidth: (j['sliderWidth'] as num?)?.toInt() ?? 0,
        sliderHeight: (j['sliderHeight'] as num?)?.toInt() ?? 0,
      );
}

class TrackPoint {
  final int x;
  final int y;
  final String type;
  final int t;

  const TrackPoint({
    required this.x,
    required this.y,
    required this.type,
    required this.t,
  });

  Map<String, dynamic> toJson() => {'x': x, 'y': y, 'type': type, 't': t};
}

class SliderResult {
  final int bgImageWidth;
  final int bgImageHeight;
  final int sliderImageWidth;
  final int sliderImageHeight;
  final String startSlidingTime;
  final String entSlidingTime;
  final List<TrackPoint> trackList;

  const SliderResult({
    required this.bgImageWidth,
    required this.bgImageHeight,
    required this.sliderImageWidth,
    required this.sliderImageHeight,
    required this.startSlidingTime,
    required this.entSlidingTime,
    required this.trackList,
  });

  Map<String, dynamic> toJson() => {
        'bgImageWidth': bgImageWidth,
        'bgImageHeight': bgImageHeight,
        'sliderImageWidth': sliderImageWidth,
        'sliderImageHeight': sliderImageHeight,
        'startSlidingTime': startSlidingTime,
        'entSlidingTime': entSlidingTime,
        'trackList': trackList.map((e) => e.toJson()).toList(),
      };
}

class PendingBooking {
  final String pendingId;
  final String source;
  final String ruleId;
  final String ruleName;
  final int venueId;
  final String venueName;
  final String date;
  final List<AreaSlot> slots;
  final double totalPrice;
  final CaptchaData captcha;
  final int backupCount;
  final String notice;
  final DateTime? expiresAt;

  const PendingBooking({
    required this.pendingId,
    required this.source,
    this.ruleId = '',
    this.ruleName = '',
    required this.venueId,
    required this.venueName,
    required this.date,
    required this.slots,
    required this.totalPrice,
    required this.captcha,
    this.backupCount = 0,
    this.notice = '',
    this.expiresAt,
  });

  factory PendingBooking.fromJson(Map<String, dynamic> j) => PendingBooking(
        pendingId: (j['pendingId'] as String?) ?? '',
        source: (j['source'] as String?) ?? 'manual',
        ruleId: (j['ruleId'] as String?) ?? '',
        ruleName: (j['ruleName'] as String?) ?? '',
        venueId: (j['venueId'] as num?)?.toInt() ?? 0,
        venueName: (j['venueName'] as String?) ?? '',
        date: (j['date'] as String?) ?? '',
        slots: ((j['slots'] as List?) ?? const [])
            .map((e) => AreaSlot.fromJson(Map<String, dynamic>.from(e as Map)))
            .toList(),
        totalPrice: (j['totalPrice'] as num?)?.toDouble() ?? 0.0,
        captcha: CaptchaData.fromJson(
            Map<String, dynamic>.from((j['captcha'] as Map?) ?? const {})),
        backupCount: (j['backupCount'] as num?)?.toInt() ?? 0,
        notice: (j['notice'] as String?) ?? '',
        expiresAt: j['expiresAt'] != null
            ? DateTime.tryParse(j['expiresAt'].toString())
            : null,
      );
}

class PayResult {
  final bool success;
  final String orderId;
  final String platformOrderId;
  final double paidAmount;
  final bool passwordNeeded;
  final String errorKind;
  final String message;
  final String paymentUrl;

  const PayResult({
    required this.success,
    this.orderId = '',
    this.platformOrderId = '',
    this.paidAmount = 0,
    this.passwordNeeded = false,
    this.errorKind = '',
    this.message = '',
    this.paymentUrl = '',
  });

  factory PayResult.fromJson(Map<String, dynamic> j) => PayResult(
        success: (j['success'] as bool?) ?? false,
        orderId: (j['orderId'] as String?) ?? '',
        platformOrderId: (j['platformOrderId'] as String?) ?? '',
        paidAmount: (j['paidAmount'] as num?)?.toDouble() ?? 0.0,
        passwordNeeded: (j['passwordNeeded'] as bool?) ?? false,
        errorKind: (j['errorKind'] as String?) ?? '',
        message: (j['message'] as String?) ?? '',
        paymentUrl: (j['paymentUrl'] as String?) ?? '',
      );
}

class BookingResult {
  final bool success;
  final String orderId;
  final double price;
  final String message;
  final String errorKind;
  final String paymentUrl;
  final PayResult? payment;

  const BookingResult({
    required this.success,
    this.orderId = '',
    this.price = 0,
    this.message = '',
    this.errorKind = '',
    this.paymentUrl = '',
    this.payment,
  });

  factory BookingResult.fromJson(Map<String, dynamic> j) => BookingResult(
        success: (j['success'] as bool?) ?? false,
        orderId: (j['orderId'] as String?) ?? '',
        price: (j['price'] as num?)?.toDouble() ?? 0.0,
        message: (j['message'] as String?) ?? '',
        errorKind: (j['errorKind'] as String?) ?? '',
        paymentUrl: (j['paymentUrl'] as String?) ?? '',
        payment: j['payment'] is Map
            ? PayResult.fromJson(Map<String, dynamic>.from(j['payment'] as Map))
            : null,
      );

  BookingResult copyWith({PayResult? payment}) => BookingResult(
        success: success,
        orderId: orderId,
        price: price,
        message: message,
        errorKind: errorKind,
        paymentUrl: paymentUrl,
        payment: payment ?? this.payment,
      );
}

class SubmitOutcome {
  final BookingResult result;
  final PayResult? payment;
  final PendingBooking? nextPending;
  final bool enginePaused;

  const SubmitOutcome({
    required this.result,
    this.payment,
    this.nextPending,
    this.enginePaused = false,
  });

  factory SubmitOutcome.fromJson(Map<String, dynamic> j) => SubmitOutcome(
        result: BookingResult.fromJson(
            Map<String, dynamic>.from((j['result'] as Map?) ?? const {})),
        payment: j['payment'] is Map
            ? PayResult.fromJson(Map<String, dynamic>.from(j['payment'] as Map))
            : null,
        nextPending: j['nextPending'] != null
            ? PendingBooking.fromJson(
                Map<String, dynamic>.from(j['nextPending'] as Map))
            : null,
        enginePaused: (j['enginePaused'] as bool?) ?? false,
      );
}

class OrderDetail {
  final String date;
  final String timeSlot;
  final String areaName;
  final double price;
  final String serviceId;
  final String serviceName;

  const OrderDetail({
    required this.date,
    required this.timeSlot,
    required this.areaName,
    required this.price,
    required this.serviceId,
    required this.serviceName,
  });

  factory OrderDetail.fromJson(Map<String, dynamic> j) => OrderDetail(
        date: (j['date'] as String?) ?? '',
        timeSlot: (j['timeSlot'] as String?) ?? '',
        areaName: (j['areaName'] as String?) ?? '',
        price: (j['price'] as num?)?.toDouble() ?? 0.0,
        serviceId: (j['serviceId'] as String?) ?? '',
        serviceName: (j['serviceName'] as String?) ?? '',
      );
}

class OrderInfo {
  final String orderId;
  final int status;
  final String statusText;
  final String venueName;
  final String createdAt;
  final double price;
  final List<OrderDetail> details;
  final bool canPay;
  final bool canCancel;
  final bool hasStarted;
  final String paymentUrl;

  const OrderInfo({
    required this.orderId,
    required this.status,
    required this.statusText,
    required this.venueName,
    required this.createdAt,
    required this.price,
    required this.details,
    required this.canPay,
    required this.canCancel,
    required this.hasStarted,
    required this.paymentUrl,
  });

  factory OrderInfo.fromJson(Map<String, dynamic> j) => OrderInfo(
        orderId: (j['orderId'] as String?) ?? '',
        status: (j['status'] as num?)?.toInt() ?? 0,
        statusText: (j['statusText'] as String?) ?? '',
        venueName: (j['venueName'] as String?) ?? '',
        createdAt: (j['createdAt'] as String?) ?? '',
        price: (j['price'] as num?)?.toDouble() ?? 0.0,
        details: ((j['details'] as List?) ?? const [])
            .map((e) => OrderDetail.fromJson(Map<String, dynamic>.from(e as Map)))
            .toList(),
        canPay: (j['canPay'] as bool?) ?? false,
        canCancel: (j['canCancel'] as bool?) ?? false,
        hasStarted: (j['hasStarted'] as bool?) ?? false,
        paymentUrl: (j['paymentUrl'] as String?) ?? '',
      );
}

class OrderPage {
  final List<OrderInfo> orders;
  final int page;
  final int pageSize;
  final int? total;
  final bool hasMore;
  final String oauthLoginUrl;

  const OrderPage({
    required this.orders,
    required this.page,
    required this.pageSize,
    this.total,
    this.hasMore = false,
    this.oauthLoginUrl = '',
  });

  factory OrderPage.fromJson(Map<String, dynamic> j) => OrderPage(
        orders: ((j['orders'] as List?) ?? const [])
            .map((e) => OrderInfo.fromJson(Map<String, dynamic>.from(e as Map)))
            .toList(),
        page: (j['page'] as num?)?.toInt() ?? 1,
        pageSize: (j['pageSize'] as num?)?.toInt() ?? 20,
        total: (j['total'] as num?)?.toInt(),
        hasMore: (j['hasMore'] as bool?) ?? false,
        oauthLoginUrl: (j['oauthLoginUrl'] as String?) ?? '',
      );
}
