#pragma once
#include "layout.h"
#include "platform.h"

namespace foldarc {
// Only the unclaimed part of the title row is a move handle. Tab presses
// and buttons keep their own mouse capture and drag/drop semantics.
class WindowCaption final : public QToolBar {
    QPoint press;
    bool moving = false;

    bool isHandle(QPoint point) const {
        for (auto *child = childAt(point); child && child != this; child = child->parentWidget())
            if (qobject_cast<QAbstractButton *>(child) || qobject_cast<QTabBar *>(child))
                return false;
        return rect().contains(point);
    }

    void mousePressEvent(QMouseEvent *event) override {
        moving = event->button() == Qt::LeftButton && isHandle(event->pos()) && !window()->isFullScreen();
        if (!moving)
            return QToolBar::mousePressEvent(event);
        press = event->globalPosition().toPoint();
        event->accept();
    }
    void mouseMoveEvent(QMouseEvent *event) override {
        if (!moving || !(event->buttons() & Qt::LeftButton))
            return QToolBar::mouseMoveEvent(event);
        if ((event->globalPosition().toPoint() - press).manhattanLength() >= QApplication::startDragDistance()) {
            moving = false;
            window()->windowHandle()->startSystemMove();
        }
        event->accept();
    }
    void mouseReleaseEvent(QMouseEvent *event) override {
        moving = false;
        QToolBar::mouseReleaseEvent(event);
    }
    void mouseDoubleClickEvent(QMouseEvent *event) override {
        moving = false;
        if (event->button() != Qt::LeftButton || !isHandle(event->pos()) || window()->isFullScreen())
            return QToolBar::mouseDoubleClickEvent(event);
        platform::doubleClickCaption(*window());
        event->accept();
    }

  public:
    explicit WindowCaption(QMainWindow *owner) : QToolBar("标题", owner) {
        owner->addToolBar(this);
        setObjectName("caption");
        setContextMenuPolicy(Qt::PreventContextMenu);
        toggleViewAction()->setVisible(false);
    }
};
} // namespace foldarc
