#pragma once
#include "appearance.h"
#include <QtEndian>

namespace foldarc {
inline QImage decodePreview(QByteArray encoded) {
    QBuffer stream(&encoded);
    stream.open(QIODevice::ReadOnly);
    QImageReader reader(&stream);
    reader.setAutoTransform(true);
    auto size = reader.size();
    if (size.isValid() && qint64(size.width()) * size.height() > 4000000)
        reader.setScaledSize(size.scaled(2000, 2000, Qt::KeepAspectRatio));
    return reader.read();
}
// One bounded paint surface. Magnification changes the viewport transform,
// never the number of allocated document pixels.
inline QImage pageImage(const QJsonObject &frame) {
    auto raw = QByteArray::fromBase64(frame.value("rgba").toString().toLatin1());
    if (raw.size() >= 8) {
        quint32 w = qFromLittleEndian<quint32>(raw.data()), h = qFromLittleEndian<quint32>(raw.data() + 4);
        if (w > 0 && h > 0 && w <= 2048 && h <= 2048 && raw.size() == 8 + 4 * w * h)
            return QImage(reinterpret_cast<const uchar *>(raw.constData() + 8), w, h, QImage::Format_RGBA8888)
                .copy();
    }
    const auto drawing = frame.value("drawing").toObject();
    if (drawing.isEmpty())
        return decodePreview(QByteArray::fromBase64(frame.value("image").toString().toLatin1()));
    int w = drawing.value("w").toInt(), h = drawing.value("h").toInt();
    if (w < 1 || h < 1 || w > 2048 || h > 2048)
        return {};
    QImage result(w, h, QImage::Format_RGB32);
    result.fill(Qt::white);
    QPainter p(&result);
    p.setRenderHints(QPainter::Antialiasing | QPainter::SmoothPixmapTransform);
    for (const auto item : drawing.value("ops").toArray()) {
        auto op = item.toArray();
        if (op.size() < 3)
            continue;
        auto b = op[1].toArray();
        if (b.size() != 4)
            continue;
        int x = b[0].toInt(), y = b[1].toInt(), r = b[2].toInt(), bottom = b[3].toInt(),
            color = op[2].toInt();
        QColor ink(color & 255, (color >> 8) & 255, (color >> 16) & 255);
        QRect bounds(x, y, r - x, bottom - y);
        if (op[0] == "fill")
            p.fillRect(bounds, ink);
        else if (op[0] == "line") {
            p.setPen(QPen(ink, 2));
            p.drawLine(x, y, r, bottom);
        } else if (op[0] == "text" && op.size() == 6) {
            auto f = layout::interfaceFont();
            f.setPixelSize(qBound(8, op[3].toInt(), 144));
            p.setFont(f);
            p.setPen(ink);
            auto flags =
                op[4].toBool() ? int(Qt::TextSingleLine) | int(Qt::AlignVCenter) : int(Qt::TextWordWrap);
            p.drawText(bounds, flags, op[5].toString());
        } else if (op[0] == "image") {
            auto raster = decodePreview(QByteArray::fromBase64(op[2].toString().toLatin1()));
            if (!raster.isNull())
                p.drawImage(bounds, raster);
        }
    }
    return result;
}
class PageView final : public QAbstractScrollArea {
    void resizeEvent(QResizeEvent *e) override {
        QAbstractScrollArea::resizeEvent(e);
        fit();
    }
    void paintEvent(QPaintEvent *) override {
        QPainter p(viewport());
        p.setRenderHint(QPainter::SmoothPixmapTransform);
        p.drawImage(
            QRect(qMax(0, (viewport()->width() - scaled.width()) / 2) - horizontalScrollBar()->value(),
                  0 - verticalScrollBar()->value(), scaled.width(), scaled.height()),
            image);
    }
    QSize scaled;

  public:
    QImage image;
    double zoom = 1;
    void fit() {
        if (image.isNull())
            return;
        scaled = image.size().scaled(qMax(1, maximumViewportSize().width() - 12),
                                     qMax(1, maximumViewportSize().height() - 12), Qt::KeepAspectRatio) *
                 zoom;
        horizontalScrollBar()->setRange(0, qMax(0, scaled.width() - viewport()->width()));
        verticalScrollBar()->setRange(0, qMax(0, scaled.height() - viewport()->height()));
        viewport()->update();
    }
};
class Reader final : public QWidget {
    QToolBar *pages = new QToolBar, *controls = new QToolBar;
    QAction *minus, *plus, *prev, *next, *read, *fit;
    QSpinBox *number = new QSpinBox;
    QToolButton *sheet = new QToolButton;
    QLineEdit *query = new QLineEdit;
    PageView *page = new PageView;
    QTextBrowser *text;
    QString original, plain;
    int index = 1, count = 0;
    void refresh() {
        bool image = !page->image.isNull();
        bool show = image && !read->isChecked();
        page->setVisible(show);
        text->setVisible(!show);
        controls->setVisible(image);
        pages->setVisible(image && count > 1);
        read->setVisible(!plain.isEmpty());
        for (auto *a : {minus, fit, plus})
            a->setEnabled(show);
        field->setVisible(!show && !plain.isEmpty());
        if (!show && image)
            text->setPlainText(plain);
        page->fit();
    }
    void gotoPage(int at) {
        if (at != index && at >= 1 && at <= count)
            jump(at);
    }
    Field *field;

  public:
    std::function<void(int)> jump;
    QAbstractScrollArea *body() const {
        if (page->isVisible())
            return page;
        return text;
    }
    bool scrollKey(int key) {
        auto *bar = body()->verticalScrollBar();
        if (!bar->maximum() && body() == page)
            return false;
        switch (key) {
        case Qt::Key_Up:
            bar->triggerAction(QAbstractSlider::SliderSingleStepSub);
            break;
        case Qt::Key_Down:
            bar->triggerAction(QAbstractSlider::SliderSingleStepAdd);
            break;
        case Qt::Key_PageUp:
            bar->triggerAction(QAbstractSlider::SliderPageStepSub);
            break;
        case Qt::Key_PageDown:
            bar->triggerAction(QAbstractSlider::SliderPageStepAdd);
            break;
        case Qt::Key_Home:
            bar->setValue(bar->minimum());
            break;
        case Qt::Key_End:
            bar->setValue(bar->maximum());
            break;
        default:
            return false;
        }
        return true;
    }
    bool hasImage() const { return !page->image.isNull(); }
#ifdef FOLDARC_UI_TEST
    bool verifyText(const QString &sample) const {
        if (!page->image.save("document-page.png"))
            return false;
        QTextLayout probe(sample, layout::interfaceFont());
        probe.beginLayout();
        auto line = probe.createLine();
        if (line.isValid())
            line.setLineWidth(2048);
        probe.endLayout();
        const auto runs = probe.glyphRuns();
        if (runs.isEmpty())
            return false;
        for (const auto &run : runs)
            if (run.glyphIndexes().contains(0))
                return false;
        return true;
    }
    QStringList paintedText;
#endif
    explicit Reader(QTextBrowser *browser) : text(browser) {
        auto *v = new QVBoxLayout(this);
        v->setContentsMargins(0, 0, 0, 0);
        v->setSpacing(3);
        for (auto *bar : {pages, controls}) {
            bar->setMovable(false);
            bar->setIconSize({16, 16});
            bar->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Fixed);
            v->addWidget(bar);
        }
        prev = pages->addAction("‹", this, [this] { gotoPage(index - 1); });
        prev->setToolTip("上一页");
        number->setButtonSymbols(QSpinBox::NoButtons);
        number->setAlignment(Qt::AlignCenter);
        number->setMaximumWidth(94);
        pages->addWidget(number);
        connect(number, &QSpinBox::editingFinished, this, [this] { gotoPage(number->value()); });
        next = pages->addAction("›", this, [this] { gotoPage(index + 1); });
        next->setToolTip("下一页");
        sheet->setPopupMode(QToolButton::InstantPopup);
        pages->addWidget(sheet);
        minus = controls->addAction("−", this, [this] {
            page->zoom = qMax(.5, page->zoom / 1.3);
            page->fit();
        });
        fit = controls->addAction("适应", this, [this] {
            page->zoom = 1;
            page->fit();
        });
        plus = controls->addAction("+", this, [this] {
            page->zoom = qMin(8., page->zoom * 1.3);
            page->fit();
        });
        read = controls->addAction("正文", this, [this] { refresh(); });
        read->setCheckable(true);
        field = new Field(query, false, "readFind");
        query->setPlaceholderText("查找正文");
        query->setClearButtonEnabled(true);
        connect(query, &QLineEdit::returnPressed, this, [this] {
            if (query->text().isEmpty())
                return;
            if (!text->find(query->text())) {
                text->moveCursor(QTextCursor::Start);
                text->find(query->text());
            }
        });
        v->addWidget(field);
        v->addWidget(page, 1);
        v->addWidget(text, 1);
        page->setFrameStyle(QFrame::NoFrame);
        text->setOpenExternalLinks(false);
        refresh();
    }
    bool updateContent(const QJsonObject &frame, const QString &key) {
        if (key != original || frame.value("resetPreview").toBool()) {
            if (key != original) {
                page->zoom = 1;
                query->clear();
                read->setChecked(false);
            }
            original = key;
            page->image = {};
            plain.clear();
            count = 0;
            refresh();
        }
        if (frame.contains("image") || frame.contains("drawing") || frame.contains("rgba")) {
            page->image = pageImage(frame);
#ifdef FOLDARC_UI_TEST
            paintedText.clear();
            for (const auto &value : frame.value("drawing").toObject().value("ops").toArray()) {
                auto op = value.toArray();
                if (op.size() == 6 && op[0] == "text")
                    paintedText.append(op[5].toString());
            }
#endif
            index = qMax(1, frame.value("previewPage").toInt());
            count = frame.value("previewPages").toInt();
            number->setRange(1, qMax(1, count));
            number->setSuffix(" / " + QString::number(count));
            number->setValue(index);
            prev->setEnabled(index > 1);
            next->setEnabled(index < count);
            QString name = frame.value("sheet").toString();
            sheet->setToolTip(name);
            sheet->setText(sheet->fontMetrics().elidedText(name, Qt::ElideRight, 76));
            if (auto *old = sheet->menu())
                old->deleteLater();
            auto *menu = new QMenu(sheet);
            for (auto pair : {qMakePair("上一工作表", "prevSheet"), qMakePair("下一工作表", "nextSheet")}) {
                int at = frame.value(pair.second).toInt();
                menu->addAction(pair.first, this, [this, at] { gotoPage(at); })->setEnabled(at > 0);
            }
            sheet->setMenu(menu);
            sheet->setVisible(!name.isEmpty());
            plain = frame.value("reading").toString();
            if (plain.isEmpty())
                read->setChecked(false);
            page->verticalScrollBar()->setValue(0);
            page->horizontalScrollBar()->setValue(0);
            refresh();
        }
        if (!hasImage() && frame.contains("text")) {
            plain = frame.value("text").toString().trimmed();
            field->setVisible(!plain.isEmpty() && frame.value("selected").toInt() == 1);
        }
        return hasImage();
    }
};
} // namespace foldarc
