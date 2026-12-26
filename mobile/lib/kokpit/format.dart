/// Numbers as Turkish readers write them.
String percent(double v, {int digits = 0}) =>
    v < 0 ? '—' : '%${v.toStringAsFixed(digits).replaceAll('.', ',')}';

String bytes(num v) {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  var n = v.toDouble();
  var i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  final digits = i == 0 || n >= 100 ? 0 : 1;
  return '${n.toStringAsFixed(digits).replaceAll('.', ',')} ${units[i]}';
}

String length(Duration d) {
  if (d.inDays > 0) return '${d.inDays} gün ${d.inHours % 24} sa';
  if (d.inHours > 0) return '${d.inHours} sa ${d.inMinutes % 60} dk';
  if (d.inMinutes > 0) return '${d.inMinutes} dk';
  return '${d.inSeconds} sn';
}

String moment(DateTime t) {
  String two(int n) => n.toString().padLeft(2, '0');
  return '${two(t.day)}.${two(t.month)}.${t.year} ${two(t.hour)}:${two(t.minute)}';
}
